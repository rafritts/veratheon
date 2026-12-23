package app

import (
	"context"
	"path/filepath"
	"strings"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/mux/hostcfg"
	"github.com/rafritts/veratheon-tyrant/internal/mux/peers"
	"github.com/rafritts/veratheon-tyrant/internal/tailnet"
)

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

func (s *Server) observeTailscale(st *peers.TailscaleStatusData) {
	s.tsMu.Lock()
	defer s.tsMu.Unlock()
	if st == nil {
		s.tsMachine = nil
		return
	}
	selfName := ""
	if st.Self != nil {
		selfName = peers.DNSName(st.Self.DNSName)
		if selfName == "" {
			selfName = strings.TrimSpace(st.Self.HostName)
		}
	}
	s.tsMachine = map[string]any{
		"running": st.BackendState == "Running",
		"state":   st.BackendState,
		"name":    selfName,
	}
	idx := map[string]tailnetNodeMeta{}
	addNode := func(n *peers.TailscaleNode) {
		if n == nil {
			return
		}
		dns := peers.DNSName(n.DNSName)
		name := strings.TrimSpace(n.HostName)
		if name == "" {
			name = dns
		}
		meta := tailnetNodeMeta{Name: name, DNS: dns, OS: strings.TrimSpace(n.OS)}
		for _, ip := range n.TailscaleIPs {
			ip = strings.ToLower(strings.TrimSpace(ip))
			if ip != "" {
				idx[ip] = meta
			}
		}
	}
	addNode(st.Self)
	for _, p := range st.Peer {
		pc := p
		addNode(&pc)
	}
	s.tsIndex = idx
}

func (s *Server) tsSnapshot() (map[string]any, map[string]tailnetNodeMeta) {
	s.tsMu.Lock()
	defer s.tsMu.Unlock()
	var mach map[string]any
	if s.tsMachine != nil {
		mach = make(map[string]any, len(s.tsMachine))
		for k, v := range s.tsMachine {
			mach[k] = v
		}
	}
	idx := make(map[string]tailnetNodeMeta, len(s.tsIndex))
	for k, v := range s.tsIndex {
		idx[k] = v
	}
	return mach, idx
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
