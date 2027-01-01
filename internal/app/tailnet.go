package app

import (
	"net"
	"net/http"
	"strconv"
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
	ownedIPs := map[string]bool{}
	ownerLogin := ""
	known := false
	tagged := st.BackendState == "Running" && st.Self != nil && len(st.Self.Tags) > 0

	addNode := func(n *peers.TailscaleNode, owned bool) {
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
			ip = normaliseIP(ip)
			if ip != "" {
				idx[ip] = meta
				if owned {
					ownedIPs[ip] = true
				}
			}
		}
	}
	if st.BackendState == "Running" && st.Self != nil && st.Self.UserID != 0 && len(st.Self.Tags) == 0 {
		known = true
		if u, ok := st.User[strconv.FormatInt(st.Self.UserID, 10)]; ok {
			ownerLogin = strings.ToLower(strings.TrimSpace(u.LoginName))
		}
		addNode(st.Self, true)
		for _, p := range st.Peer {
			pc := p
			isOwned := pc.UserID == st.Self.UserID && len(pc.Tags) == 0 && pc.AltSharerUserID == 0 && !pc.ShareeNode
			addNode(&pc, isOwned)
		}
	} else {
		addNode(st.Self, false)
		for _, p := range st.Peer {
			pc := p
			addNode(&pc, false)
		}
	}
	s.tsIndex = idx
	s.tsKnown = known
	s.tsTagged = tagged
	s.tsOwnerLogin = ownerLogin
	s.tsOwnedIPs = ownedIPs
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

func isLoopbackHost(hostHeader string) bool {
	h := peers.HostOnly(hostHeader)
	return h == "127.0.0.1" || h == "localhost" || h == "[::1]"
}

func normaliseIP(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if h, _, err := net.SplitHostPort(s); err == nil {
		s = h
	}
	s = strings.Trim(s, "[]")
	ip := net.ParseIP(s)
	if ip == nil {
		return ""
	}
	return strings.ToLower(ip.String())
}

func lastForwardedIP(xff string) string {
	if xff == "" {
		return ""
	}
	parts := strings.Split(xff, ",")
	for i := len(parts) - 1; i >= 0; i-- {
		if ip := normaliseIP(parts[i]); ip != "" {
			return ip
		}
	}
	return ""
}

func (s *Server) isTailscaleTagged() bool {
	s.tsMu.Lock()
	defer s.tsMu.Unlock()
	return s.tsTagged
}

func (s *Server) isTailscaleOwner(login, clientIP string) (known bool, ok bool) {
	s.tsMu.Lock()
	defer s.tsMu.Unlock()
	if !s.tsKnown {
		return false, false
	}
	if login == "" || clientIP == "" {
		return true, false
	}
	if s.tsOwnerLogin != "" && !strings.EqualFold(login, s.tsOwnerLogin) {
		return true, false
	}
	return true, s.tsOwnedIPs[clientIP]
}

// checkTailscaleCaller verifies that requests arriving via Tailscale Serve (or any
// non-loopback Host / forwarded header) belong to one of the owner's untagged tailnet
// devices. Direct loopback requests (and explicitly configured ExtraHosts/HasFixed
// without proxy headers) are allowed locally.
func (s *Server) checkTailscaleCaller(r *http.Request) (int, string) {
	xff := strings.TrimSpace(strings.Join(r.Header.Values("X-Forwarded-For"), ","))
	tsLogin := strings.TrimSpace(r.Header.Get("Tailscale-User-Login"))
	if xff == "" && tsLogin == "" && (isLoopbackHost(r.Host) || s.cfg.HasFixed || s.hostNames.IsExtra(r.Host)) {
		return 0, ""
	}
	clientIP := lastForwardedIP(xff)
	known, ok := s.isTailscaleOwner(tsLogin, clientIP)
	if ok {
		return 0, ""
	}
	// Refresh once on miss only when Tailscale identity hasn't settled yet or a caller
	// presents a matching login from a newly added owned device.
	if !known || (tsLogin != "" && clientIP != "") {
		s.peers.RefreshOnDemand()
		known, ok = s.isTailscaleOwner(tsLogin, clientIP)
		if ok {
			return 0, ""
		}
	}
	if !known {
		if s.isTailscaleTagged() {
			return http.StatusForbidden, "Tagged Tailscale nodes are not supported; sign in as an untagged user-owned Tailscale node"
		}
		return http.StatusServiceUnavailable, "This host cannot verify Tailscale identity yet; try again in a moment"
	}
	return http.StatusForbidden, "Forbidden Tailscale caller"
}
