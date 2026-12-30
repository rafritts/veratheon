package attention

import (
	"context"
	"sync"
	"time"

	"github.com/rafritts/veratheon/internal/mux/tmux"
)

const (
	quietDuration  = 5 * time.Second
	minWork        = 8 * time.Second
	inputGrace     = 2 * time.Second
	notifyCooldown = time.Second
	syncEvery      = 3 * time.Second
	visibleTTL     = 45 * time.Second
)

// State is the public attention payload returned in session listings.
type State struct {
	Kind  string `json:"kind"`
	Text  string `json:"text,omitempty"`
	Agent string `json:"agent,omitempty"`
	By    string `json:"by,omitempty"`
	At    int64  `json:"at"`
	Seq   int    `json:"seq"`
	pane  string
}

type paneActivity struct {
	runStart time.Time
	lastOut  time.Time
	timer    *time.Timer
	deciding bool
	scanner  *Scanner
}

type sessWatch struct {
	sid         string
	proc        *tmux.ControlProcess
	panes       map[string]*paneActivity
	att         *State
	lastInput   time.Time
	lastNotify  time.Time
	bellPending bool
}

type viewer struct {
	sid     string
	visible bool
	at      time.Time
}

// Tracker watches every owned tmux session and emits onChange callbacks.
type Tracker struct {
	tm       *tmux.Client
	ownedIDs func(context.Context) ([]string, error)

	mu         sync.Mutex
	ignorePIDs func() map[int]bool
	sessions   map[string]*sessWatch
	viewers    map[any]*viewer
	listeners  []func()
	seq        int
	stopped    bool
	ctx        context.Context
	cancel     context.CancelFunc
}

// New starts background session syncing and attention detection.
func New(tm *tmux.Client, ownedIDs func(context.Context) ([]string, error)) *Tracker {
	ctx, cancel := context.WithCancel(context.Background())
	t := &Tracker{
		tm:       tm,
		ownedIDs: ownedIDs,
		sessions: map[string]*sessWatch{},
		viewers:  map[any]*viewer{},
		ctx:      ctx,
		cancel:   cancel,
	}
	go t.syncLoop()
	return t
}

// OnChange registers a callback invoked whenever any session's attention changes.
func (t *Tracker) OnChange(fn func()) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.listeners = append(t.listeners, fn)
}

// SetIgnorePIDs registers a provider returning tmux client PIDs (such as browser
// control attachments) that must not count as live local terminal typing.
func (t *Tracker) SetIgnorePIDs(fn func() map[int]bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.ignorePIDs = fn
}

func (t *Tracker) emit() {
	t.mu.Lock()
	fns := append([]func(){}, t.listeners...)
	t.mu.Unlock()
	for _, fn := range fns {
		fn()
	}
}

// Get returns a copy of sid's current attention state, or nil.
func (t *Tracker) Get(sid string) *State {
	t.mu.Lock()
	defer t.mu.Unlock()
	s := t.sessions[sid]
	if s == nil || s.att == nil {
		return nil
	}
	cp := *s.att
	return &cp
}

// FlagAgent marks sid as wanting the owner with an agent-supplied message.
func (t *Tracker) FlagAgent(sid, text string) bool {
	return t.raise(sid, State{Kind: "notify", Text: text, By: "agent"})
}

// ClearAgent clears an agent-raised attention flag on sid.
func (t *Tracker) ClearAgent(sid string) bool {
	t.mu.Lock()
	s := t.sessions[sid]
	if s == nil || s.att == nil || s.att.By != "agent" {
		t.mu.Unlock()
		return false
	}
	s.att = nil
	t.mu.Unlock()
	t.emit()
	return true
}

// ClearAllAgent clears every agent-raised flag across all sessions.
func (t *Tracker) ClearAllAgent() {
	t.mu.Lock()
	changed := false
	for _, s := range t.sessions {
		if s.att != nil && s.att.By == "agent" {
			s.att = nil
			changed = true
		}
	}
	t.mu.Unlock()
	if changed {
		t.emit()
	}
}

// PIDs returns the PIDs of attention's listening control clients.
func (t *Tracker) PIDs() map[int]bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	out := map[int]bool{}
	for _, s := range t.sessions {
		if p := s.proc.PID(); p > 0 {
			out[p] = true
		}
	}
	return out
}

// NoteInput records that the owner typed into sid from a browser.
func (t *Tracker) NoteInput(sid string) {
	t.mu.Lock()
	if s := t.sessions[sid]; s != nil {
		s.lastInput = time.Now()
	}
	t.mu.Unlock()
}

// SetViewer tracks whether key (a WebSocket pointer) is visibly viewing sid.
func (t *Tracker) SetViewer(key any, sid string, visible bool) {
	t.mu.Lock()
	t.viewers[key] = &viewer{sid: sid, visible: visible, at: time.Now()}
	cleared := false
	if visible {
		if s := t.sessions[sid]; s != nil && s.att != nil {
			s.att = nil
			cleared = true
		}
	}
	t.mu.Unlock()
	if cleared {
		t.emit()
	}
}

// RemoveViewer unregisters a closed WebSocket viewer.
func (t *Tracker) RemoveViewer(key any) {
	t.mu.Lock()
	delete(t.viewers, key)
	t.mu.Unlock()
}

// Refresh triggers an immediate session sync.
func (t *Tracker) Refresh() { go t.syncOnce() }

// Stop stops all background watchers.
func (t *Tracker) Stop() {
	t.mu.Lock()
	t.stopped = true
	var procs []*tmux.ControlProcess
	for _, s := range t.sessions {
		if s.proc != nil {
			procs = append(procs, s.proc)
		}
	}
	t.sessions = map[string]*sessWatch{}
	t.mu.Unlock()
	t.cancel()
	for _, p := range procs {
		p.Close()
	}
}

func (t *Tracker) viewedLocked(sid string) bool {
	now := time.Now()
	for _, v := range t.viewers {
		if v.sid == sid && v.visible && now.Sub(v.at) < visibleTTL {
			return true
		}
	}
	return false
}

func (t *Tracker) raise(sid string, att State) bool {
	t.mu.Lock()
	s := t.sessions[sid]
	if s == nil || t.viewedLocked(sid) {
		t.mu.Unlock()
		return false
	}
	if s.att != nil && att.Kind != "notify" {
		t.mu.Unlock()
		return false
	}
	t.seq++
	att.At = time.Now().UnixMilli()
	att.Seq = t.seq
	s.att = &att
	t.mu.Unlock()
	t.emit()
	return true
}

func (t *Tracker) clear(sid string, onlyKind string) {
	t.mu.Lock()
	s := t.sessions[sid]
	if s == nil || s.att == nil || (onlyKind != "" && s.att.Kind != onlyKind) {
		t.mu.Unlock()
		return
	}
	s.att = nil
	t.mu.Unlock()
	t.emit()
}
