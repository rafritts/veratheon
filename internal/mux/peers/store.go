package peers

import (
	"encoding/json"
	"sort"
	"time"

	"github.com/rafritts/veratheon/internal/mux/hostcfg"
)

func (m *Manager) loadDisk() {
	var disk peersDisk
	_ = hostcfg.ReadJSON(m.dir, peersFile, &disk)
	for _, o := range disk.Manual {
		if NormaliseOrigin(o, 0) == o && !sliceHas(m.manual, o) {
			m.manual = append(m.manual, o)
		}
	}
	for _, id := range disk.Hidden {
		if hostcfg.ValidHostID(id) && !sliceHas(m.hidden, id) {
			m.hidden = append(m.hidden, id)
		}
	}
	now := time.Now().UnixMilli()
	seenOrigin := map[string]bool{}
	for _, k := range disk.Known {
		if k.ID == m.hostID || !hostcfg.ValidHostID(k.ID) {
			continue
		}
		if NormaliseOrigin(k.Origin, 0) != k.Origin || seenOrigin[k.Origin] {
			continue
		}
		if k.Source != "tailscale" && k.Source != "manual" && k.Source != "fixed" {
			continue
		}
		if k.LastSeen <= 0 || k.LastSeen > now+60_000 || k.Interface < 1 {
			continue
		}
		if _, dup := m.peers[k.ID]; dup {
			continue
		}
		seenOrigin[k.Origin] = true
		cp := k
		cp.reachable = false
		cp.savedSeen = k.LastSeen
		m.peers[k.ID] = &cp
	}
	b, _ := json.Marshal(m.diskSnapshotLocked())
	m.written = string(b)
}

func (m *Manager) diskSnapshotLocked() peersDisk {
	known := make([]peerRecord, 0, len(m.peers))
	for _, p := range m.peers {
		known = append(known, peerRecord{
			ID:          p.ID,
			Name:        p.Name,
			Color:       p.Color,
			Origin:      p.Origin,
			Source:      p.Source,
			LastSeen:    p.savedSeen,
			Interface:   p.Interface,
			Build:       p.Build,
			CommittedAt: p.CommittedAt,
			CloudLinked: p.CloudLinked,
		})
	}
	sort.Slice(known, func(i, j int) bool { return known[i].ID < known[j].ID })
	return peersDisk{
		Manual: append([]string{}, m.manual...),
		Hidden: append([]string{}, m.hidden...),
		Known:  known,
	}
}

func (m *Manager) persistLocked() {
	snap := m.diskSnapshotLocked()
	b, _ := json.Marshal(snap)
	if string(b) == m.written {
		return
	}
	if m.dir != "" {
		if err := hostcfg.WriteJSON(m.dir, peersFile, snap); err == nil {
			m.written = string(b)
		}
	}
}

func (m *Manager) vouchedLocked(origin string, now time.Time) bool {
	if sliceHas(m.manual, origin) {
		return true
	}
	if m.hasFixed {
		return m.fixedSet[origin]
	}
	return m.tsVouched[origin] && !m.tsVouchedAt.IsZero() && now.Sub(m.tsVouchedAt) <= m.timings.Grace
}

func (m *Manager) trustedLocked(p *peerRecord, now time.Time) bool {
	if sliceHas(m.hidden, p.ID) {
		return false
	}
	if now.UnixMilli()-p.LastSeen > int64(m.timings.Trust/time.Millisecond) {
		return false
	}
	return m.vouchedLocked(p.Origin, now)
}

func (m *Manager) refuteLocked(origin, unlessID string) {
	for id, p := range m.peers {
		if p.Origin == origin && id != unlessID {
			delete(m.peers, id)
		}
	}
}

func (m *Manager) vouchDoneLocked() {
	if !m.vouchTried {
		m.vouchTried = true
		close(m.vouchCh)
	}
}

// IsTrusted reports whether origin belongs to a currently trusted, non-hidden peer.
func (m *Manager) IsTrusted(origin string) bool {
	if origin == "" {
		return false
	}
	now := time.Now()
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, p := range m.peers {
		if p.Origin == origin && m.trustedLocked(p, now) {
			return true
		}
	}
	return false
}

// RelayTarget returns the verified peer target for host id, or nil if untrusted.
func (m *Manager) RelayTarget(id string) *RelayTarget {
	now := time.Now()
	m.mu.Lock()
	defer m.mu.Unlock()
	p := m.peers[id]
	if p == nil || !m.trustedLocked(p, now) {
		return nil
	}
	return &RelayTarget{ID: p.ID, Name: p.Name, Origin: p.Origin}
}

// TailnetOrigin returns this host's own tailnet origin from the last good Tailscale answer.
func (m *Manager) TailnetOrigin() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.tsSelf
}

// PageOrigins returns all trusted peer origins allowed in the page's CSP.
func (m *Manager) PageOrigins() []string {
	now := time.Now()
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []string
	for _, p := range m.peers {
		if m.trustedLocked(p, now) {
			out = append(out, p.Origin)
		}
	}
	return out
}

// CloudPeer is the lightweight metadata reported for a trusted Tailscale peer
// in the host's Veratheon Cloud heartbeat (never session output or files).
type CloudPeer struct {
	HostID      string `json:"host_id"`
	Name        string `json:"name"`
	Color       string `json:"color,omitempty"`
	Origin      string `json:"origin"`
	Build       string `json:"build,omitempty"`
	Reachable   bool   `json:"reachable"`
	CloudLinked *bool  `json:"cloud_linked,omitempty"`
}

// CloudPeers returns all currently trusted, non-hidden peers sorted by name.
func (m *Manager) CloudPeers() []CloudPeer {
	now := time.Now()
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]CloudPeer, 0, len(m.peers))
	for _, p := range m.peers {
		if !m.trustedLocked(p, now) {
			continue
		}
		var linked *bool
		if p.CloudLinked != nil {
			v := *p.CloudLinked
			linked = &v
		}
		out = append(out, CloudPeer{
			HostID:      p.ID,
			Name:        p.Name,
			Color:       p.Color,
			Origin:      p.Origin,
			Build:       p.Build,
			Reachable:   p.reachable,
			CloudLinked: linked,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Name != out[j].Name {
			return out[i].Name < out[j].Name
		}
		return out[i].HostID < out[j].HostID
	})
	return out
}

// Snapshot returns the JSON-ready peer list state for /api/peers.
func (m *Manager) Snapshot() map[string]any {
	now := time.Now()
	m.mu.Lock()
	defer m.mu.Unlock()
	peerList := make([]map[string]any, 0, len(m.peers))
	for _, p := range m.peers {
		entry := map[string]any{
			"id":          p.ID,
			"name":        p.Name,
			"color":       p.Color,
			"origin":      p.Origin,
			"build":       p.Build,
			"committedAt": p.CommittedAt,
			"interface":   p.Interface,
			"source":      p.Source,
			"lastSeen":    p.LastSeen,
			"reachable":   p.reachable,
			"trusted":     m.trustedLocked(p, now),
			"hidden":      sliceHas(m.hidden, p.ID),
		}
		if p.CloudLinked != nil {
			entry["cloudLinked"] = *p.CloudLinked
		}
		peerList = append(peerList, entry)
	}
	manualList := make([]manualState, 0, len(m.manual))
	for _, o := range m.manual {
		if st, ok := m.manualStatus[o]; ok {
			manualList = append(manualList, *st)
		} else {
			manualList = append(manualList, manualState{Origin: o})
		}
	}
	discovery := "tailscale"
	if m.hasFixed {
		discovery = "fixed"
	}
	var refreshed any
	if m.lastRefresh > 0 {
		refreshed = m.lastRefresh
	}
	return map[string]any{
		"peers":       peerList,
		"manual":      manualList,
		"hidden":      append([]string{}, m.hidden...),
		"discovery":   discovery,
		"refreshedAt": refreshed,
	}
}

// AddManual validates, persists, and probes a manual peer address.
func (m *Manager) AddManual(input string) string {
	origin := NormaliseOrigin(input, m.port)
	if origin == "" {
		return ""
	}
	m.mu.Lock()
	if !sliceHas(m.manual, origin) {
		if len(m.manual) >= 32 {
			m.mu.Unlock()
			return ""
		}
		m.manual = append(m.manual, origin)
		m.persistLocked()
	}
	m.mu.Unlock()
	m.Refresh(true)
	return origin
}

// RemoveManual deletes a manual peer address.
func (m *Manager) RemoveManual(input string) bool {
	origin := NormaliseOrigin(input, m.port)
	if origin == "" {
		return false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if !sliceHas(m.manual, origin) {
		return false
	}
	m.manual = sliceRemove(m.manual, origin)
	delete(m.manualStatus, origin)
	for id, p := range m.peers {
		if p.Origin == origin && p.Source == "manual" {
			delete(m.peers, id)
		}
	}
	m.persistLocked()
	return true
}

// SetHidden marks or unmarks a peer host ID as hidden.
func (m *Manager) SetHidden(id string, on bool) bool {
	if !hostcfg.ValidHostID(id) {
		return false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if on {
		if !sliceHas(m.hidden, id) {
			if len(m.hidden) >= 32 {
				return false
			}
			m.hidden = append(m.hidden, id)
		}
	} else {
		m.hidden = sliceRemove(m.hidden, id)
	}
	m.persistLocked()
	return true
}

func sliceHas(xs []string, v string) bool {
	for _, x := range xs {
		if x == v {
			return true
		}
	}
	return false
}

func sliceRemove(xs []string, v string) []string {
	out := make([]string, 0, len(xs))
	for _, x := range xs {
		if x != v {
			out = append(out, x)
		}
	}
	return out
}
