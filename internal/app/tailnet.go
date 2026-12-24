package app

import (
	"strings"

	"github.com/rafritts/veratheon/internal/mux/peers"
)

type tailnetNodeMeta struct {
	Name string
	DNS  string
	OS   string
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
