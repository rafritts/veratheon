package app

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/rafritts/veratheon/internal/mux/files"
	"github.com/rafritts/veratheon/internal/mux/hostcfg"
	"github.com/rafritts/veratheon/internal/mux/peers"
	"github.com/rafritts/veratheon/internal/mux/sessions"
	"github.com/rafritts/veratheon/internal/obs"
)

var pushKeyRe = regexp.MustCompile(`^[A-Za-z0-9_-]{8,64}/\$\d+$`)

// ContentSecurityPolicy builds the per-response CSP allowing self and trusted peers.
func ContentSecurityPolicy(peerOrigins []string) string {
	connect := []string{"'self'"}
	img := []string{"'self'", "data:", "blob:"}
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

// ServeHTTP routes HTTP, WebSocket, peer relay, and MCP requests.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if status, msg := s.hostRefusal(r.Host); status != 0 {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		setSecHeaders(w.Header(), nil)
		w.WriteHeader(status)
		_, _ = io.WriteString(w, msg)
		return
	}
	if status, msg := s.checkTailscaleCaller(r); status != 0 {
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

	// Unified Streamable HTTP MCP endpoint (direct loopback only).
	if r.URL.Path == "/mcp" || strings.HasPrefix(r.URL.Path, "/mcp/") {
		setSecHeaders(w.Header(), nil)
		w.Header().Set("Cache-Control", "no-store")
		if r.Header.Get("X-Forwarded-For") != "" || r.Header.Get("Tailscale-User-Login") != "" || !isLoopbackHost(r.Host) {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "MCP is available on local loopback only"})
			return
		}
		if r.Header.Get("Origin") != "" && !originMatches(r) {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "Cross-origin MCP request refused"})
			return
		}
		if sfs := r.Header.Get("Sec-Fetch-Site"); sfs == "cross-site" || sfs == "same-site" {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "Cross-site MCP request refused"})
			return
		}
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
	if peers.CanonicalOrigin(origin) == "" {
		return false
	}
	u, err := url.Parse(origin)
	if err != nil {
		return false
	}
	wantHTTPS := r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") || !isLoopbackHost(host)
	if wantHTTPS && u.Scheme != "https" {
		return false
	}
	if !wantHTTPS && u.Scheme != "http" {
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
	if s.isCloudOrigin(r) && s.hasCloudBrowserToken(r) {
		return "cloud"
	}
	if s.peers.IsTrusted(o) {
		return "peer"
	}
	if u, err := url.Parse(o); err == nil && strings.HasSuffix(strings.ToLower(u.Hostname()), ".ts.net") {
		s.peers.RefreshOnDemand()
		if s.peers.IsTrusted(o) {
			return "peer"
		}
	}
	return "foreign"
}

func crossSite(r *http.Request, access string) bool {
	sfs := r.Header.Get("Sec-Fetch-Site")
	return (sfs == "cross-site" || sfs == "same-site") && access != "peer" && access != "cloud"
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
		writePreflight(w, r, "Content-Type")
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
		if len(parts) != 2 {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "Not found"})
			return
		}
		if r.Method == http.MethodGet {
			_, cloudLinked := s.currentCloudConfig()
			writeJSON(w, http.StatusOK, map[string]any{
				"id":          s.cfg.Build.ID,
				"version":     s.cfg.Build.Version,
				"git":         s.cfg.Build.Git,
				"builtAt":     s.cfg.Build.BuiltAt,
				"committedAt": s.cfg.Build.CommittedAt,
				"host": map[string]any{
					"id":          s.host.ID(),
					"name":        s.host.Name(),
					"color":       s.host.Color(),
					"interface":   hostcfg.InterfaceVersion,
					"cloudLinked": cloudLinked,
				},
			})
			return
		}
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "Method not allowed"})
	case "device-settings":
		if len(parts) != 2 {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "Not found"})
			return
		}
		s.handleDeviceSettings(w, r)
	case "host", "peers":
		s.handleHostOrPeers(w, r, parts, access)
	case "push":
		s.handlePush(w, r, parts, access)
	case "sessions":
		s.handleSessions(w, r, parts)
	case "ws-ticket":
		if len(parts) != 2 {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "Not found"})
			return
		}
		s.handleWSTicket(w, r, access)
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
		writeBodyErr(w, err, "")
		return
	}
	if machine == "" {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "This host cannot tell which machine is asking"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"machine": true, "settings": s.devSet.Put(machine, body.Settings)})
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

func writeBodyErr(w http.ResponseWriter, err error, fallbackMsg string) {
	if obs.CodeOf(err) == obs.TooLarge {
		writeJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"error": "Body too large"})
		return
	}
	msg := "Invalid JSON"
	if fallbackMsg != "" {
		msg = fallbackMsg
	}
	writeJSON(w, http.StatusBadRequest, map[string]string{"error": msg})
}

func writeSessionErr(w http.ResponseWriter, err error) {
	var se *sessions.Error
	if errors.As(err, &se) {
		writeJSON(w, se.Status, map[string]string{"error": se.Message})
		return
	}
	writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "Internal server error"})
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
	writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "Internal server error"})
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
		return strconv.FormatFloat(x, 'f', -1, 64)
	default:
		return ""
	}
}

func truncStr(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max])
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	b, _ := json.Marshal(v)
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	setSecHeaders(w.Header(), nil)
	w.WriteHeader(status)
	_, _ = w.Write(b)
}

func clampDim(raw string, def, max int) int {
	n, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil || n < 2 {
		return def
	}
	if n > max {
		return max
	}
	return n
}
