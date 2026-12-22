package host

import (
	"sort"
	"time"
)

// Snapshot is what the cache holds, for /debug/state.
type Snapshot struct {
	Workspaces    []WorkspaceState `json:"workspaces"`
	Bytes         int64            `json:"bytes"`          // installed copies
	InFlightBytes int64            `json:"inflight_bytes"` // downloads not yet installed
	Budget        int64            `json:"budget"`
	PullsInFlight int              `json:"pulls_in_flight"`
}

// WorkspaceState is one entry of a Snapshot.
type WorkspaceState struct {
	ID       string    `json:"id"`
	Cached   bool      `json:"cached"`
	Size     int64     `json:"size"`
	ETag     string    `json:"etag"`
	LastUsed time.Time `json:"last_used"`
	Pins     int       `json:"pins"`
}

// Snapshot reports what is cached, sorted by workspace id.
func (c *Cache) Snapshot() Snapshot {
	c.mu.Lock()
	defer c.mu.Unlock()
	s := Snapshot{InFlightBytes: c.inflight, Budget: c.cfg.Budget, PullsInFlight: c.pulling}
	for _, e := range c.entries {
		s.Bytes += e.size
		s.Workspaces = append(s.Workspaces, WorkspaceState{
			ID: e.id, Cached: e.cached, Size: e.size, ETag: e.etag, LastUsed: e.lastUsed, Pins: e.pins,
		})
	}
	sort.Slice(s.Workspaces, func(i, j int) bool { return s.Workspaces[i].ID < s.Workspaces[j].ID })
	return s
}
