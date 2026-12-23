package peers

import (
	"sync"
	"time"
)

// ReachTracker caches reachability lookups for TTL.
type ReachTracker struct {
	mu        sync.Mutex
	portFn    func() int
	askStatus func() *TailscaleStatusData
	tsBin     string
	askMach   bool
	builtInFn func() (bool, *BuiltInStatus)
	ttl       time.Duration
	timeout   time.Duration

	last    *ReachState
	at      time.Time
	pending chan struct{}
}

// ReachTrackerConfig configures a ReachTracker.
type ReachTrackerConfig struct {
	Port      func() int
	AskStatus func() *TailscaleStatusData
	TSBin     string
	AskMach   bool
	BuiltIn   func() (bool, *BuiltInStatus)
	TTL       time.Duration
	Timeout   time.Duration
}

// NewReachTracker creates a cached reachability tracker.
func NewReachTracker(cfg ReachTrackerConfig) *ReachTracker {
	ttl := cfg.TTL
	if ttl <= 0 {
		ttl = 15 * time.Second
	}
	to := cfg.Timeout
	if to <= 0 {
		to = 3 * time.Second
	}
	return &ReachTracker{
		portFn:    cfg.Port,
		askStatus: cfg.AskStatus,
		tsBin:     cfg.TSBin,
		askMach:   cfg.AskMach,
		builtInFn: cfg.BuiltIn,
		ttl:       ttl,
		timeout:   to,
	}
}

// Port returns the server's bound port.
func (t *ReachTracker) Port() int {
	if t.portFn != nil {
		return t.portFn()
	}
	return 8372
}

// Last returns the most recent cached ReachState without waiting.
func (t *ReachTracker) Last() *ReachState {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.last == nil {
		return nil
	}
	cp := *t.last
	return &cp
}

// Get returns the current ReachState, refreshing if stale or fresh is true.
func (t *ReachTracker) Get(fresh bool) ReachState {
	t.mu.Lock()
	if !fresh && t.last != nil && time.Since(t.at) < t.ttl {
		r := *t.last
		t.mu.Unlock()
		return r
	}
	if t.pending != nil {
		ch := t.pending
		t.mu.Unlock()
		<-ch
		t.mu.Lock()
		defer t.mu.Unlock()
		if t.last != nil {
			return *t.last
		}
		return ReachState{State: "unknown"}
	}
	ch := make(chan struct{})
	t.pending = ch
	t.mu.Unlock()

	var builtInOn bool
	var builtIn *BuiltInStatus
	if t.builtInFn != nil {
		builtInOn, builtIn = t.builtInFn()
	}
	var st *TailscaleStatusData
	var serve map[string]any
	if t.askMach {
		if t.askStatus != nil {
			st = t.askStatus()
		} else {
			st = TailscaleStatus(t.tsBin, t.timeout)
		}
		if st != nil && st.BackendState == "Running" && t.tsBin != "" {
			serve = TailscaleRawJSON(t.tsBin, []string{"serve", "status", "--json"}, t.timeout)
		}
	}
	res := DecideReach(builtInOn, builtIn, t.askMach, st, serve, t.Port())

	t.mu.Lock()
	t.last = &res
	t.at = time.Now()
	t.pending = nil
	t.mu.Unlock()
	close(ch)
	return res
}
