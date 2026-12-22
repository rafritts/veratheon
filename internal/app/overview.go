package app

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/mux/agenthub"
	"github.com/rafritts/veratheon-tyrant/internal/mux/hostcfg"
	"github.com/rafritts/veratheon-tyrant/internal/mux/peers"
	"github.com/rafritts/veratheon-tyrant/internal/tailnet"
)

const (
	overviewVersion = 1
	presenceTTL     = 40 * time.Second
	presenceVisTTL  = 8 * time.Second
	presenceMax     = 100
)

var presenceIDRe = regexp.MustCompile(`^[A-Za-z0-9_-]{1,40}$`)

// LogRing keeps the most recent server log lines for the server overview page.
type LogRing struct {
	mu    sync.Mutex
	max   int
	lines []string
}

func NewLogRing(max int) *LogRing { return &LogRing{max: max} }

func (l *LogRing) Add(line string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.lines = append(l.lines, line)
	if len(l.lines) > l.max {
		l.lines = l.lines[len(l.lines)-l.max:]
	}
}

func (l *LogRing) Lines() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]string{}, l.lines...)
}

// RequestMeta describes where an HTTP or WebSocket request arrived from.
type RequestMeta struct {
	Addr   string
	Local  bool
	Origin string
}

// RequestMetaFrom extracts client tailnet IP (via X-Forwarded-For on loopback) and Origin host.
func RequestMetaFrom(r *http.Request) RequestMeta {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	ip := net.ParseIP(host)
	isLoop := ip != nil && ip.IsLoopback()
	addr := ""
	if isLoop {
		if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
			parts := strings.Split(xff, ",")
			last := strings.ToLower(strings.TrimSpace(parts[len(parts)-1]))
			if net.ParseIP(last) != nil {
				addr = last
			}
		}
	}
	origin := ""
	if raw := r.Header.Get("Origin"); raw != "" {
		if u, err := url.Parse(raw); err == nil {
			origin = strings.ToLower(u.Host)
		}
	}
	return RequestMeta{Addr: addr, Local: addr == "" && isLoop, Origin: origin}
}

type presenceEntry struct {
	ID      string
	Name    string
	Kind    string
	Visible bool
	At      time.Time
	Meta    RequestMeta
}

// Presence tracks browser pages polling /api/sessions without an active session open.
type Presence struct {
	mu   sync.Mutex
	seen map[string]*presenceEntry
}

func NewPresence() *Presence { return &Presence{seen: map[string]*presenceEntry{}} }

func (p *Presence) pruneLocked(now time.Time) {
	for id, e := range p.seen {
		ttl := presenceTTL
		if e.Visible {
			ttl = presenceVisTTL
		}
		if now.Sub(e.At) > ttl {
			delete(p.seen, id)
		}
	}
}

func (p *Presence) Note(q url.Values, meta RequestMeta) {
	id := q.Get("device")
	if !presenceIDRe.MatchString(id) {
		return
	}
	now := time.Now()
	p.mu.Lock()
	defer p.mu.Unlock()
	if _, ok := p.seen[id]; !ok && len(p.seen) >= presenceMax {
		p.pruneLocked(now)
		if len(p.seen) >= presenceMax {
			return
		}
	}
	name, _ := agenthub.CleanText(q.Get("name"), 32, false)
	if name == "" {
		name = "Device"
	}
	kind, _ := agenthub.CleanText(q.Get("kind"), 32, false)
	p.seen[id] = &presenceEntry{
		ID:      id,
		Name:    name,
		Kind:    kind,
		Visible: q.Get("visible") != "0",
		At:      now,
		Meta:    meta,
	}
}

func (p *Presence) List() []presenceEntry {
	now := time.Now()
	p.mu.Lock()
	defer p.mu.Unlock()
	p.pruneLocked(now)
	out := make([]presenceEntry, 0, len(p.seen))
	for _, e := range p.seen {
		out = append(out, *e)
	}
	return out
}

type tailnetNodeMeta struct {
	Name string
	DNS  string
	OS   string
}

// TailnetFileConfig is the persisted tailnet.json configuration.
type TailnetFileConfig struct {
	Enabled   bool   `json:"enabled"`
	Hostname  string `json:"hostname,omitempty"`
	LogUpload bool   `json:"logUpload,omitempty"`
}

func (s *Server) tailnetConfig() TailnetFileConfig {
	var cfg TailnetFileConfig
	_ = hostcfg.ReadJSON(s.cfg.ConfigDir, "tailnet.json", &cfg)
	if cfg.Hostname == "" {
		cfg.Hostname = "veratheon-" + strings.ToLower(hostcfg.DefaultName())
	}
	return cfg
}

func (s *Server) maybeStartTailnet(ctx context.Context, port int) {
	cfg := s.tailnetConfig()
	if !cfg.Enabled {
		return
	}
	node, err := tailnet.Start(ctx, tailnet.Config{
		StateDir:   filepath.Join(s.cfg.ConfigDir, "tailnet", "state"),
		Hostname:   cfg.Hostname,
		TargetPort: port,
		LogUpload:  cfg.LogUpload,
	})
	if err != nil {
		s.logf("veratheon: built-in Tailscale did not start: %v", err)
		return
	}
	s.mu.Lock()
	s.tailnetNode = node
	s.mu.Unlock()
	s.logf("veratheon: built-in Tailscale started as %s", cfg.Hostname)
}

func (s *Server) builtInStatus() (bool, *peers.BuiltInStatus) {
	cfg := s.tailnetConfig()
	if !cfg.Enabled {
		return false, nil
	}
	s.mu.Lock()
	tn := s.tailnetNode
	s.mu.Unlock()
	if tn == nil {
		return true, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	st, err := tn.Status(ctx)
	if err != nil || st == nil {
		return true, nil
	}
	return true, &peers.BuiltInStatus{
		BackendState: st.BackendState,
		SignedIn:     st.SignedIn,
		Serving:      st.Serving,
		DNSName:      st.DNSName,
		Origin:       st.Origin,
		Missing:      st.Missing,
	}
}

func (s *Server) builtInHostNames() []string {
	_, st := s.builtInStatus()
	if st != nil && st.DNSName != "" {
		return []string{st.DNSName}
	}
	return nil
}

func (s *Server) buildOverview(ctx context.Context) map[string]any {
	list, _ := s.sessions.List(ctx, false)
	reachState := s.reach.Get(false)
	snap := s.peers.Snapshot()
	rawPeers, _ := snap["peers"].([]map[string]any)
	peerByHost := map[string]string{}
	var visiblePeers []map[string]any
	for _, p := range rawPeers {
		hidden, _ := p["hidden"].(bool)
		trusted, _ := p["trusted"].(bool)
		origin, _ := p["origin"].(string)
		name, _ := p["name"].(string)
		if trusted && origin != "" {
			if u, err := url.Parse(origin); err == nil {
				peerByHost[strings.ToLower(u.Host)] = name
			}
		}
		if !hidden {
			visiblePeers = append(visiblePeers, p)
		}
	}
	if visiblePeers == nil {
		visiblePeers = []map[string]any{}
	}

	views := s.hub.Devices("")
	devices := s.buildDevicesOverview(views, peerByHost)
	sessOut := make([]map[string]any, 0, len(list.Sessions))
	for _, sess := range list.Sessions {
		var viewers []string
		for _, d := range devices {
			if ds, ok := d["sessions"].([]string); ok {
				for _, x := range ds {
					if x == sess.ID {
						viewers = append(viewers, d["id"].(string))
						break
					}
				}
			}
		}
		if viewers == nil {
			viewers = []string{}
		}
		sessOut = append(sessOut, map[string]any{
			"id":        sess.ID,
			"name":      sess.Name,
			"title":     sess.Title,
			"label":     sess.Label,
			"agent":     sess.Agent,
			"command":   sess.Command,
			"path":      sess.Path,
			"created":   sess.Created,
			"activity":  sess.Activity,
			"attention": sess.Attention,
			"viewers":   viewers,
		})
	}

	reachObj := peers.Public(reachState)
	reachObj["words"] = peers.Words(reachState, s.Port())
	builtInOn, builtInSt := s.builtInStatus()
	builtInHeading := "Off"
	if builtInOn {
		if peers.BuiltInConnected(builtInSt) {
			builtInHeading = "Connected"
		} else {
			builtInHeading = "Starting"
		}
	}

	return map[string]any{
		"v":    overviewVersion,
		"now":  time.Now().UnixMilli(),
		"host": s.hostInfo(),
		"server": map[string]any{
			"build":       s.cfg.Build.ID,
			"git":         s.cfg.Build.Git,
			"builtAt":     s.cfg.Build.BuiltAt,
			"committedAt": s.cfg.Build.CommittedAt,
			"startedAt":   s.startedAt,
			"port":        s.Port(),
			"go":          runtime.Version(),
			"tmux":        s.tmux.VersionText,
			"os":          fmt.Sprintf("%s (%s)", runtime.GOOS, runtime.GOARCH),
			"configDir":   homeRel(s.cfg.ConfigDir, s.home),
		},
		"sessions": sessOut,
		"devices":  devices,
		"reach":    reachObj,
		"tailscale": map[string]any{
			"machine": nil,
			"builtIn": map[string]any{"on": builtInOn, "heading": builtInHeading, "rows": []any{}, "built": true},
		},
		"peers": visiblePeers,
		"agents": map[string]any{
			"enabled":   s.hub.Enabled(),
			"terminals": s.hub.Terminals(),
			"callers":   s.hub.Callers(),
			"log":       s.hub.Log(),
		},
		"update": map[string]any{"state": "idle", "output": ""},
		"log":    s.logRing.Lines(),
	}
}

func (s *Server) buildDevicesOverview(views []*agenthub.View, peerByHost map[string]string) []map[string]any {
	byID := map[string]map[string]any{}
	s.wsMu.Lock()
	metaCopy := make(map[any]RequestMeta, len(s.viewMeta))
	for k, v := range s.viewMeta {
		metaCopy[k] = v
	}
	s.wsMu.Unlock()

	for _, v := range views {
		if v.Device == nil {
			continue
		}
		id := v.Device.ID
		d, ok := byID[id]
		if !ok {
			meta := metaCopy[v.Key]
			where := "unknown"
			if meta.Local {
				where = "this-machine"
			} else if via, ok := peerByHost[meta.Origin]; ok && meta.Origin != "" {
				where = "relay"
				_ = via
			} else if meta.Addr != "" {
				where = "tailnet"
			}
			d = map[string]any{
				"id":       id,
				"name":     v.Name,
				"kind":     v.Device.Kind,
				"sessions": []string{},
				"inUse":    []string{},
				"visible":  false,
				"since":    v.At.UnixMilli(),
				"lastUse":  int64(0),
				"where":    where,
			}
			byID[id] = d
		}
		sessList := d["sessions"].([]string)
		if !containsStr(sessList, v.SID) {
			d["sessions"] = append(sessList, v.SID)
		}
		if v.State.Visible {
			d["visible"] = true
		}
		if lu := v.LastUse.UnixMilli(); lu > d["lastUse"].(int64) {
			d["lastUse"] = lu
		}
	}
	for _, p := range s.presence.List() {
		if d, ok := byID[p.ID]; ok {
			d["seen"] = p.At.UnixMilli()
			continue
		}
		where := "unknown"
		if p.Meta.Local {
			where = "this-machine"
		}
		byID[p.ID] = map[string]any{
			"id":       p.ID,
			"name":     p.Name,
			"kind":     p.Kind,
			"sessions": []string{},
			"inUse":    []string{},
			"visible":  p.Visible,
			"since":    p.At.UnixMilli(),
			"seen":     p.At.UnixMilli(),
			"lastUse":  int64(0),
			"where":    where,
		}
	}
	out := make([]map[string]any, 0, len(byID))
	for _, d := range byID {
		out = append(out, d)
	}
	sort.Slice(out, func(i, j int) bool {
		li := len(out[i]["sessions"].([]string)) > 0
		lj := len(out[j]["sessions"].([]string)) > 0
		if li != lj {
			return li
		}
		return strings.ToLower(out[i]["name"].(string)) < strings.ToLower(out[j]["name"].(string))
	})
	return out
}

func homeRel(p, home string) string {
	if p == "" {
		return ""
	}
	if p == home {
		return "~"
	}
	if home != "" && strings.HasPrefix(p, home+"/") {
		return "~" + p[len(home):]
	}
	return p
}

func containsStr(xs []string, v string) bool {
	for _, x := range xs {
		if x == v {
			return true
		}
	}
	return false
}
