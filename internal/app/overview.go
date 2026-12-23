package app

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/mux/agenthub"
	"github.com/rafritts/veratheon-tyrant/internal/mux/hostcfg"
	"github.com/rafritts/veratheon-tyrant/internal/mux/peers"
)

const overviewVersion = 1

func detectServiceKind() string {
	if os.Getenv("INVOCATION_ID") != "" {
		return "systemd"
	}
	if xpc := os.Getenv("XPC_SERVICE_NAME"); xpc != "" && xpc != "0" {
		return "launchd"
	}
	return ""
}

func (s *Server) workspaceSummaries() []map[string]any {
	if s.engine == nil {
		return []map[string]any{}
	}
	list, err := s.engine.List()
	if err != nil || len(list) == 0 {
		return []map[string]any{}
	}
	out := make([]map[string]any, 0, len(list))
	for _, m := range list {
		out = append(out, map[string]any{
			"id":   m.ID,
			"slug": m.Slug,
			"name": m.Name,
		})
	}
	return out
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

	tsMachine, tsIndex := s.tsSnapshot()
	views := s.hub.Devices("")
	devices := s.buildDevicesOverview(views, peerByHost, tsIndex)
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
	builtInRows := [][]string{}
	if builtInOn {
		cfg := s.tailnetConfig()
		builtInRows = append(builtInRows, []string{"Hostname", cfg.Hostname})
		if peers.BuiltInConnected(builtInSt) {
			builtInHeading = "Connected"
			if addr := peers.HelperAddress(builtInSt); addr != "" {
				builtInRows = append(builtInRows, []string{"Address", addr})
			}
		} else if builtInSt != nil {
			builtInHeading = "Pending (" + builtInSt.BackendState + ")"
			if len(builtInSt.Missing) > 0 {
				builtInRows = append(builtInRows, []string{"Needs", strings.Join(builtInSt.Missing, ", ")})
			}
		} else {
			builtInHeading = "Starting"
		}
	}

	s.mu.Lock()
	mcpMounted := s.mcpHandler != nil
	s.mu.Unlock()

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
			"service":     detectServiceKind(),
			"go":          runtime.Version(),
			"tmux":        s.tmux.VersionText,
			"os":          fmt.Sprintf("%s (%s)", runtime.GOOS, runtime.GOARCH),
			"configDir":   hostcfg.TildePath(s.cfg.ConfigDir, s.home),
			"mcp": map[string]any{
				"mounted":  mcpMounted,
				"endpoint": fmt.Sprintf("http://127.0.0.1:%d/mcp", s.Port()),
			},
		},
		"workspaces": s.workspaceSummaries(),
		"sessions":   sessOut,
		"devices":    devices,
		"reach":      reachObj,
		"tailscale": map[string]any{
			"machine": tsMachine,
			"builtIn": map[string]any{"on": builtInOn, "heading": builtInHeading, "rows": builtInRows, "built": true},
		},
		"peers": visiblePeers,
		"agents": map[string]any{
			"enabled":   s.hub.Enabled(),
			"terminals": s.hub.Terminals(),
			"callers":   s.hub.Callers(),
			"log":       s.hub.Log(),
		},
		"log": s.logRing.Lines(),
	}
}

func (s *Server) buildDevicesOverview(views []*agenthub.View, peerByHost map[string]string, tsIndex map[string]tailnetNodeMeta) []map[string]any {
	byID := map[string]map[string]any{}
	s.wsMu.Lock()
	metaCopy := make(map[any]RequestMeta, len(s.viewMeta))
	for k, v := range s.viewMeta {
		metaCopy[k] = v
	}
	s.wsMu.Unlock()

	describeMeta := func(meta RequestMeta) (where, via, addr string, ts any) {
		where = "unknown"
		addr = meta.Addr
		if meta.Local {
			where = "this-machine"
		} else if name, ok := peerByHost[meta.Origin]; ok && meta.Origin != "" {
			where = "relay"
			via = name
		} else if meta.Addr != "" {
			where = "tailnet"
			if node, ok := tsIndex[meta.Addr]; ok && node.Name != "" {
				ts = map[string]any{"name": node.Name, "os": node.OS}
			}
		}
		return where, via, addr, ts
	}

	now := time.Now()
	for _, v := range views {
		if v.Device == nil {
			continue
		}
		id := v.Device.ID
		d, ok := byID[id]
		if !ok {
			where, via, addr, ts := describeMeta(metaCopy[v.Key])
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
			if via != "" {
				d["via"] = via
			}
			if addr != "" {
				d["address"] = addr
			}
			if ts != nil {
				d["tailscale"] = ts
			}
			byID[id] = d
		}
		sessList := d["sessions"].([]string)
		if !containsStr(sessList, v.SID) {
			d["sessions"] = append(sessList, v.SID)
		}
		if v.State.Visible {
			d["visible"] = true
			if !v.LastUse.IsZero() && now.Sub(v.LastUse) < 30*time.Second {
				inUse := d["inUse"].([]string)
				if !containsStr(inUse, v.SID) {
					d["inUse"] = append(inUse, v.SID)
				}
			}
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
		where, via, addr, ts := describeMeta(p.Meta)
		d := map[string]any{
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
		if via != "" {
			d["via"] = via
		}
		if addr != "" {
			d["address"] = addr
		}
		if ts != nil {
			d["tailscale"] = ts
		}
		byID[p.ID] = d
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

func containsStr(xs []string, v string) bool {
	for _, x := range xs {
		if x == v {
			return true
		}
	}
	return false
}
