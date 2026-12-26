// Package control attaches a browser WebSocket to a tmux session through its
// own `tmux -C` control-mode client, forwarding raw pane output, seeding
// history/screen/cursor/modes atomically, and coordinating window size
// ownership across devices.
package control

import (
	"context"
	"sync"
	"time"

	"github.com/rafritts/veratheon/internal/mux/tmux"
)

const softClaimWindow = 8 * time.Second

// SizeClient is one browser connection participating in a session's size ownership.
type SizeClient struct {
	Follow       bool
	LastUse      time.Time
	ReportOwner  func()
	ResizeWindow func()
}

type sizeState struct {
	sid     string
	owner   *SizeClient
	clients map[*SizeClient]bool
	windows map[string]bool
}

// SizeCoordinator tracks per-session window-size ownership across browser clients.
type SizeCoordinator struct {
	tm     *tmux.Client
	mu     sync.Mutex
	states map[string]*sizeState
}

// NewSizeCoordinator creates a coordinator bound to tm.
func NewSizeCoordinator(tm *tmux.Client) *SizeCoordinator {
	return &SizeCoordinator{tm: tm, states: map[string]*sizeState{}}
}

func (sc *SizeCoordinator) stateLocked(sid string) *sizeState {
	st, ok := sc.states[sid]
	if !ok {
		st = &sizeState{sid: sid, clients: map[*SizeClient]bool{}, windows: map[string]bool{}}
		sc.states[sid] = st
	}
	return st
}

// Join registers c on session sid.
func (sc *SizeCoordinator) Join(sid string, c *SizeClient) {
	sc.mu.Lock()
	defer sc.mu.Unlock()
	sc.stateLocked(sid).clients[c] = true
}

// Touch records recent interactive use for c under the coordinator lock.
func (sc *SizeCoordinator) Touch(c *SizeClient) {
	sc.mu.Lock()
	c.LastUse = time.Now()
	sc.mu.Unlock()
}

// IsOwner reports whether c currently owns sid's size.
func (sc *SizeCoordinator) IsOwner(sid string, c *SizeClient) bool {
	sc.mu.Lock()
	defer sc.mu.Unlock()
	st := sc.states[sid]
	return st != nil && st.owner == c
}

// RecordWindow notes a tmux window ID whose window-size was pinned.
func (sc *SizeCoordinator) RecordWindow(sid, winID string) {
	if winID == "" {
		return
	}
	sc.mu.Lock()
	defer sc.mu.Unlock()
	if st := sc.states[sid]; st != nil {
		st.windows[winID] = true
	}
}

// SetOwner hands sid's size ownership to c and notifies every attached client.
func (sc *SizeCoordinator) SetOwner(sid string, c *SizeClient) {
	sc.mu.Lock()
	st := sc.stateLocked(sid)
	st.owner = c
	peers := make([]*SizeClient, 0, len(st.clients))
	for x := range st.clients {
		peers = append(peers, x)
	}
	sc.mu.Unlock()
	for _, x := range peers {
		if x.ReportOwner != nil {
			x.ReportOwner()
		}
	}
	if c != nil && c.ResizeWindow != nil {
		c.ResizeWindow()
	}
}

// BusyOther reports whether another client on sid saw real input recently.
func (sc *SizeCoordinator) BusyOther(sid string, c *SizeClient) bool {
	sc.mu.Lock()
	defer sc.mu.Unlock()
	st := sc.states[sid]
	if st == nil {
		return false
	}
	now := time.Now()
	for x := range st.clients {
		if x != c && !x.LastUse.IsZero() && now.Sub(x.LastUse) < softClaimWindow {
			return true
		}
	}
	return false
}

// Leave removes c from sid, handing ownership to the next most-recently-used
// follower or releasing pinned tmux window sizes when the last client leaves.
func (sc *SizeCoordinator) Leave(sid string, c *SizeClient) {
	sc.mu.Lock()
	st := sc.states[sid]
	if st == nil {
		sc.mu.Unlock()
		return
	}
	delete(st.clients, c)
	if len(st.clients) == 0 {
		delete(sc.states, sid)
		wins := make([]string, 0, len(st.windows))
		for w := range st.windows {
			wins = append(wins, w)
		}
		sc.mu.Unlock()
		sc.releaseWindows(wins)
		return
	}
	if st.owner != c {
		sc.mu.Unlock()
		return
	}
	var next *SizeClient
	var followers []*SizeClient
	for x := range st.clients {
		if !x.Follow {
			continue
		}
		followers = append(followers, x)
		if !x.LastUse.IsZero() && (next == nil || x.LastUse.After(next.LastUse)) {
			next = x
		}
	}
	if next == nil && len(followers) == 1 {
		next = followers[0]
	}
	st.owner = next
	peers := make([]*SizeClient, 0, len(st.clients))
	for x := range st.clients {
		peers = append(peers, x)
	}
	sc.mu.Unlock()
	for _, x := range peers {
		if x.ReportOwner != nil {
			x.ReportOwner()
		}
	}
	if next != nil && next.ResizeWindow != nil {
		next.ResizeWindow()
	}
}

// ReleaseAll unsets window-size on every window pinned by this process.
func (sc *SizeCoordinator) ReleaseAll(ctx context.Context) {
	sc.mu.Lock()
	var wins []string
	for _, st := range sc.states {
		for w := range st.windows {
			wins = append(wins, w)
		}
	}
	sc.states = map[string]*sizeState{}
	sc.mu.Unlock()
	sc.releaseWindowsCtx(ctx, wins)
}

func (sc *SizeCoordinator) releaseWindows(wins []string) {
	if len(wins) == 0 {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		sc.releaseWindowsCtx(ctx, wins)
	}()
}

func (sc *SizeCoordinator) releaseWindowsCtx(ctx context.Context, wins []string) {
	for _, w := range wins {
		_, _ = sc.tm.Run(ctx, []string{"set-option", "-w", "-u", "-t", w, "window-size"}, tmux.RunOpts{Timeout: 2 * time.Second})
	}
}
