package app

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/mux/files"
	"github.com/rafritts/veratheon-tyrant/internal/mux/hostcfg"
	"github.com/rafritts/veratheon-tyrant/internal/mux/peers"
	"github.com/rafritts/veratheon-tyrant/internal/mux/sessions"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

var pushKeyRe = regexp.MustCompile(`^[A-Za-z0-9_-]{8,64}/\$\d+$`)

// ContentSecurityPolicy builds the per-response CSP allowing self and trusted peers.
func ContentSecurityPolicy(peerOrigins []string) string {
	connect := []string{"'self'"}
	img := []string{"'self'", "data:"}
	for _, o := range peerOrigins {
		connect = append(connect, o)
		if strings.HasPrefix(o, "https://") {
			connect = append(connect, "wss://"+o[len("https://"):])
		} else if strings.HasPrefix(o, "http://") {
			connect = append(connect, "ws://"+o[len("http://"):])
		}
		img = append(img, o)
	}
	return "default-src 'self'; connect-src " + strings.Join(connect, " ") +
		"; img-src " + strings.Join(img, " ") +
		"; style-src 'self' 'unsafe-inline'; script-src 'self'; frame-ancestors 'none'"
}

func setSecHeaders(h http.Header, peerOrigins []string) {
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("X-Frame-Options", "DENY")
	if h.Get("Content-Security-Policy") == "" {
		h.Set("Content-Security-Policy", ContentSecurityPolicy(peerOrigins))
	}
}

// ServeHTTP routes HTTP, WebSocket, peer relay, local workspace storage, and MCP requests.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if status, msg := s.hostRefusal(r.Host); status != 0 {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		setSecHeaders(w.Header(), nil)
		w.WriteHeader(status)
		_, _ = io.WriteString(w, msg)
		return
	}

	// Peer relay (both HTTP and WebSocket upgrades).
	if peers.IsPeerRequest(r.URL.Path) {
		s.handleRelay(w, r)
		return
	}

	// Unified Streamable HTTP MCP endpoint.
	if r.URL.Path == "/mcp" || strings.HasPrefix(r.URL.Path, "/mcp/") {
		s.mu.Lock()
		h := s.mcpHandler
		s.mu.Unlock()
		if h == nil {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "MCP handler not mounted"})
			return
		}
		h.ServeHTTP(w, r)
		return
	}

	// Local Veratheon workspace storage/blobs signed endpoints.
	if s.engine != nil && (strings.HasPrefix(r.URL.Path, "/fsstore/") || strings.HasPrefix(r.URL.Path, "/fsblobs/")) {
		s.engine.Handler().ServeHTTP(w, r)
		return
	}

	// WebSocket session attach.
	if r.URL.Path == "/ws" {
		s.handleWS(w, r)
		return
	}

	// REST API.
	if strings.HasPrefix(r.URL.Path, "/api/") {
		s.handleAPIRoute(w, r)
		return
	}

	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		setSecHeaders(w.Header(), nil)
		w.WriteHeader(http.StatusMethodNotAllowed)
		_, _ = io.WriteString(w, "Method not allowed")
		return
	}

	if strings.HasPrefix(r.URL.Path, "/fonts-own/") {
		s.serveOwnFont(w, r)
		return
	}
	s.serveStatic(w, r)
}

func (s *Server) hostRefusal(hostHeader string) (int, string) {
	if hostHeader == "" {
		return http.StatusForbidden, "Forbidden host"
	}
	switch s.hostNames.Check(hostHeader) {
	case "ok":
		return 0, ""
	case "unknown":
		return http.StatusServiceUnavailable, "This host does not know its Tailscale name yet; try again in a moment"
	default:
		return http.StatusForbidden, "Forbidden host"
	}
}

func originMatches(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	host := r.Host
	if origin == "" || host == "" || origin == "null" {
		return false
	}
	u, err := url.Parse(origin)
	if err != nil {
		return false
	}
	return strings.EqualFold(u.Host, host)
}

func (s *Server) originAccess(r *http.Request) string {
	origin := r.Header.Get("Origin")
	if origin == "" {
		return "none"
	}
	if originMatches(r) {
		return "same"
	}
	o := peers.CanonicalOrigin(origin)
	if o == "" {
		return "foreign"
	}
	if s.peers.IsTrusted(o) {
		return "peer"
	}
	s.peers.RefreshOnDemand()
	if s.peers.IsTrusted(o) {
		return "peer"
	}
	if s.isCloudOrigin(r) && s.hasCloudBrowserToken(r) {
		return "cloud"
	}
	return "foreign"
}

func crossSite(r *http.Request, access string) bool {
	return r.Header.Get("Sec-Fetch-Site") == "cross-site" && access != "peer" && access != "cloud"
}

func (s *Server) handleAPIRoute(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Vary", "Origin")
	if s.isCloudPreflight(r) {
		s.writeCloudPreflight(w, r)
		return
	}
	access := s.originAccess(r)
	if access == "peer" || access == "cloud" {
		w.Header().Set("Access-Control-Allow-Origin", r.Header.Get("Origin"))
	}
	if r.Method == http.MethodOptions && access == "peer" {
		h := w.Header()
		h.Set("Access-Control-Allow-Methods", "GET, HEAD, POST, PUT, DELETE")
		h.Set("Access-Control-Allow-Headers", "Content-Type")
		h.Set("Access-Control-Max-Age", "600")
		h.Set("Cache-Control", "no-store")
		if r.Header.Get("Access-Control-Request-Private-Network") == "true" {
			h.Set("Access-Control-Allow-Private-Network", "true")
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}
	refused := access == "foreign" || crossSite(r, access) ||
		(access == "none" && r.Method != http.MethodGet && r.Method != http.MethodHead)
	if refused {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "Cross-origin request refused"})
		return
	}

	parts := splitPath(r.URL.Path)
	if len(parts) < 2 {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "Not found"})
		return
	}
	switch parts[1] {
	case "build":
		if len(parts) == 2 && r.Method == http.MethodGet {
			writeJSON(w, http.StatusOK, map[string]any{
				"id":          s.cfg.Build.ID,
				"git":         s.cfg.Build.Git,
				"builtAt":     s.cfg.Build.BuiltAt,
				"committedAt": s.cfg.Build.CommittedAt,
				"host": map[string]any{
					"id":        s.host.ID(),
					"name":      s.host.Name(),
					"color":     s.host.Color(),
					"interface": hostcfg.InterfaceVersion,
				},
			})
			return
		}
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "Method not allowed"})
	case "device-settings":
		s.handleDeviceSettings(w, r)
	case "host", "peers":
		s.handleHostOrPeers(w, r, parts)
	case "push":
		s.handlePush(w, r, parts, access)
	case "sessions":
		s.handleSessions(w, r, parts)
	default:
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "Not found"})
	}
}

func (s *Server) handleDeviceSettings(w http.ResponseWriter, r *http.Request) {
	machine := hostcfg.MachineOf(r)
	if r.Method == http.MethodGet {
		settings := map[string]hostcfg.SettingValue{}
		if machine != "" {
			settings = s.devSet.Get(machine)
		}
		writeJSON(w, http.StatusOK, map[string]any{"machine": machine != "", "settings": settings})
		return
	}
	if r.Method != http.MethodPut {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "Method not allowed"})
		return
	}
	var body struct {
		Settings map[string]hostcfg.SettingValue `json:"settings"`
	}
	if err := readJSONBody(r, 64*1024, &body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if machine == "" {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "This host cannot tell which machine is asking"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"machine": true, "settings": s.devSet.Put(machine, body.Settings)})
}

func (s *Server) handleHostOrPeers(w http.ResponseWriter, r *http.Request, parts []string) {
	m := r.Method
	if parts[1] == "host" {
		if len(parts) == 2 {
			switch m {
			case http.MethodGet:
				writeJSON(w, http.StatusOK, s.hostInfo())
			case http.MethodPut:
				var body map[string]any
				if err := readJSONBody(r, 64*1024, &body); err != nil {
					writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
					return
				}
				if rawCol, ok := body["color"]; ok {
					colStr, _ := rawCol.(string)
					if _, valid := hostcfg.CleanColor(colStr); !valid {
						writeJSON(w, http.StatusBadRequest, map[string]string{"error": "A colour is one of: " + strings.Join(hostcfg.HostColors, ", ") + ", or none"})
						return
					}
				}
				if rawName, ok := body["name"]; ok {
					nameStr, _ := rawName.(string)
					if !s.host.SetName(nameStr) {
						writeJSON(w, http.StatusBadRequest, map[string]string{"error": "A name is at most 64 characters, with no control characters"})
						return
					}
				}
				if rawCol, ok := body["color"]; ok {
					colStr, _ := rawCol.(string)
					s.host.SetColor(colStr)
				}
				writeJSON(w, http.StatusOK, s.hostInfo())
			default:
				writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "Method not allowed"})
			}
			return
		}
		if len(parts) == 3 {
			switch parts[2] {
			case "agents":
				if m == http.MethodPut {
					var body map[string]any
					if err := readJSONBody(r, 64*1024, &body); err != nil {
						writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Expected { enabled } or { terminals }"})
						return
					}
					if v, ok := body["enabled"]; ok {
						on, _ := v.(bool)
						s.hub.SetEnabled(on)
						if !on {
							s.attention.ClearAllAgent()
							s.RefreshLists()
						}
					}
					if v, ok := body["terminals"]; ok {
						on, _ := v.(bool)
						s.hub.SetTerminals(on)
					}
				} else if m != http.MethodGet {
					writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "Method not allowed"})
					return
				}
				writeJSON(w, http.StatusOK, map[string]any{
					"enabled":   s.hub.Enabled(),
					"terminals": s.hub.Terminals(),
					"log":       s.hub.Log(),
				})
				return
			case "overview":
				if m != http.MethodGet {
					writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "Method not allowed"})
					return
				}
				writeJSON(w, http.StatusOK, s.buildOverview(r.Context()))
				return
			case "reach":
				if m != http.MethodGet {
					writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "Method not allowed"})
					return
				}
				writeJSON(w, http.StatusOK, peers.Public(s.reach.Get(false)))
				return
			case "update":
				if m == http.MethodGet {
					writeJSON(w, http.StatusOK, map[string]any{"state": "idle", "supported": false, "build": s.cfg.Build.ID})
					return
				}
				if m == http.MethodPost {
					writeJSON(w, http.StatusNotImplemented, map[string]any{"error": "Self-update is not enabled; rebuild or reinstall veratheon on this host.", "state": "idle", "build": s.cfg.Build.ID})
					return
				}
				writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "Method not allowed"})
				return
			}
		}
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "Not found"})
		return
	}

	// /api/peers
	peerList := func() map[string]any {
		snap := s.peers.Snapshot()
		snap["self"] = s.hostInfo()
		return snap
	}
	if len(parts) == 2 && m == http.MethodGet {
		writeJSON(w, http.StatusOK, peerList())
		return
	}
	if len(parts) != 3 || m != http.MethodPost {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "Not found"})
		return
	}
	if parts[2] == "refresh" {
		s.peers.Refresh(true)
		writeJSON(w, http.StatusOK, peerList())
		return
	}
	var body struct {
		Origin string `json:"origin"`
		ID     string `json:"id"`
	}
	if err := readJSONBody(r, 64*1024, &body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	switch parts[2] {
	case "add":
		if s.peers.AddManual(body.Origin) == "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Give an address like name.example or https://name.example:8372"})
			return
		}
	case "remove":
		if !s.peers.RemoveManual(body.Origin) {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "That address is not on the list"})
			return
		}
	case "hide":
		if !s.peers.SetHidden(body.ID, true) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Bad host id"})
			return
		}
	case "unhide":
		if !s.peers.SetHidden(body.ID, false) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Bad host id"})
			return
		}
	default:
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "Not found"})
		return
	}
	writeJSON(w, http.StatusOK, peerList())
}

func readJSONBody(r *http.Request, capBytes int64, dst any) error {
	data, err := io.ReadAll(io.LimitReader(r.Body, capBytes+1))
	if err != nil {
		return obs.E(obs.BadRequest, "Could not read body", err)
	}
	if int64(len(data)) > capBytes {
		return obs.E(obs.TooLarge, "Body too large", nil)
	}
	if len(strings.TrimSpace(string(data))) == 0 {
		return nil
	}
	if err := json.Unmarshal(data, dst); err != nil {
		return obs.E(obs.BadRequest, "Invalid JSON", err)
	}
	return nil
}

func writeSessionErr(w http.ResponseWriter, err error) {
	var se *sessions.Error
	if errors.As(err, &se) {
		writeJSON(w, se.Status, map[string]string{"error": se.Message})
		return
	}
	writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
}

func writeFilesErr(w http.ResponseWriter, err error) {
	var fe *files.HTTPError
	if errors.As(err, &fe) {
		body := map[string]any{"error": fe.Msg}
		for k, v := range fe.Extra {
			body[k] = v
		}
		writeJSON(w, fe.Status, body)
		return
	}
	writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
}

func splitPath(p string) []string {
	var out []string
	for _, seg := range strings.Split(p, "/") {
		if seg != "" {
			out = append(out, seg)
		}
	}
	return out
}

func stringifyIndex(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case float64:
		return strings.TrimSuffix(strings.TrimSuffix(jsonNumber(x), ".0"), ".")
	default:
		return ""
	}
}

func jsonNumber(f float64) string {
	b, _ := json.Marshal(f)
	return string(b)
}

func truncStr(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return s[:max]
}
