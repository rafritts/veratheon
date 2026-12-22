package peers

import (
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

var loopbackHosts = map[string]bool{
	"localhost": true,
	"127.0.0.1": true,
	"[::1]":     true,
}

// HostNameTimings configures refresh and wait bounds for Host-header checks.
type HostNameTimings struct {
	Gap      time.Duration
	Wait     time.Duration
	Retry    time.Duration
	RetryMax time.Duration
	Refresh  time.Duration
}

// DefaultHostNameTimings reads optional env overrides with safe defaults.
func DefaultHostNameTimings() HostNameTimings {
	ms := func(key string, def int) time.Duration {
		v := os.Getenv("VERATHEON_" + key)
		if v == "" {
			v = os.Getenv("TYRANT_" + key)
		}
		if n, err := strconv.Atoi(v); err == nil && n >= 0 {
			return time.Duration(n) * time.Millisecond
		}
		return time.Duration(def) * time.Millisecond
	}
	return HostNameTimings{
		Gap:      ms("HOST_NAMES_GAP_MS", 2000),
		Wait:     ms("HOST_NAMES_WAIT_MS", 6000),
		Retry:    ms("HOST_NAMES_RETRY_MS", 2000),
		RetryMax: ms("HOST_NAMES_RETRY_MAX_MS", 60000),
		Refresh:  ms("HOST_NAMES_REFRESH_MS", 60000),
	}
}

// HostNames validates incoming HTTP Host headers against loopback, configured
// extra hosts, this machine's Tailscale names, and the built-in tailnet device.
type HostNames struct {
	mu           sync.Mutex
	extras       map[string]bool
	statusFn     func() *TailscaleStatusData
	helperFn     func() []string
	helperPollFn func() string
	helperOnFn   func() bool
	timings      HostNameTimings

	tsNames    map[string]bool
	helperName string
	learnedAt  time.Time
	lastAsked  time.Time
	askSeq     int
	inflight   chan struct{}
	stopCh     chan struct{}
	stopped    bool
}

// HostNamesConfig configures a HostNames validator.
type HostNamesConfig struct {
	Extra        []string
	Status       func() *TailscaleStatusData
	Helper       func() []string
	HelperStatus func() string
	HelperOn     func() bool
	Timings      HostNameTimings
}

// NewHostNames constructs a HostNames validator.
func NewHostNames(cfg HostNamesConfig) *HostNames {
	t := cfg.Timings
	def := DefaultHostNameTimings()
	if t.Gap == 0 {
		t.Gap = def.Gap
	}
	if t.Wait == 0 {
		t.Wait = def.Wait
	}
	if t.Retry == 0 {
		t.Retry = def.Retry
	}
	if t.RetryMax == 0 {
		t.RetryMax = def.RetryMax
	}
	if t.Refresh == 0 {
		t.Refresh = def.Refresh
	}
	extras := map[string]bool{}
	for _, e := range cfg.Extra {
		if h := HostOnly(e); h != "" {
			extras[h] = true
		}
	}
	return &HostNames{
		extras:       extras,
		statusFn:     cfg.Status,
		helperFn:     cfg.Helper,
		helperPollFn: cfg.HelperStatus,
		helperOnFn:   cfg.HelperOn,
		timings:      t,
		tsNames:      map[string]bool{},
		stopped:      true,
	}
}

// Observe ingests a Tailscale status snapshot learned elsewhere (e.g., peer refresh).
func (h *HostNames) Observe(st *TailscaleStatusData) bool {
	names := TailscaleSelfNames(st)
	if len(names) == 0 {
		return false
	}
	m := make(map[string]bool, len(names))
	for _, n := range names {
		m[n] = true
	}
	h.mu.Lock()
	h.tsNames = m
	h.learnedAt = time.Now()
	h.mu.Unlock()
	return true
}

func (h *HostNames) noteHelperLocked(names []string) {
	if len(names) > 0 {
		if n := DNSName(names[0]); n != "" {
			h.helperName = n
		}
	}
}

func (h *HostNames) known(host string) bool {
	if loopbackHosts[host] || h.extras[host] {
		return true
	}
	var live []string
	if h.helperFn != nil {
		live = h.helperFn()
	}
	helperOn := true
	if h.helperOnFn != nil {
		helperOn = h.helperOnFn()
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.tsNames[host] {
		return true
	}
	h.noteHelperLocked(live)
	for _, n := range live {
		if DNSName(n) == host {
			return true
		}
	}
	if h.helperName != "" && h.helperName == host {
		if helperOn {
			return true
		}
		h.helperName = ""
	}
	return false
}

// Known reports whether header is currently known without triggering a refresh.
func (h *HostNames) Known(header string) bool {
	return h.known(HostOnly(header))
}

func (h *HostNames) ask() <-chan struct{} {
	h.mu.Lock()
	if h.inflight != nil {
		ch := h.inflight
		h.mu.Unlock()
		return ch
	}
	ch := make(chan struct{})
	h.inflight = ch
	h.lastAsked = time.Now()
	h.askSeq++
	h.mu.Unlock()

	go func() {
		defer func() {
			h.mu.Lock()
			h.inflight = nil
			h.mu.Unlock()
			close(ch)
		}()
		var wg sync.WaitGroup
		if h.statusFn != nil {
			wg.Add(1)
			go func() {
				defer wg.Done()
				h.Observe(h.statusFn())
			}()
		}
		if h.helperPollFn != nil {
			wg.Add(1)
			go func() {
				defer wg.Done()
				if n := DNSName(h.helperPollFn()); n != "" {
					h.mu.Lock()
					h.helperName = n
					h.mu.Unlock()
				}
			}()
		}
		wg.Wait()
	}()
	return ch
}

// Check returns "ok", "unknown" (no tailnet name learned yet -> 503), or "refused" (403).
func (h *HostNames) Check(header string) string {
	host := HostOnly(header)
	if host == "" {
		return "refused"
	}
	if h.known(host) {
		return "ok"
	}
	if !strings.HasSuffix(host, ".ts.net") {
		return "refused"
	}
	deadline := time.Now().Add(h.timings.Wait)
	h.mu.Lock()
	seq := h.askSeq
	ch := h.inflight
	h.mu.Unlock()
	if ch != nil {
		waitBounded(ch, deadline)
	}
	if h.known(host) {
		return "ok"
	}
	h.mu.Lock()
	sameSeq := h.askSeq == seq
	lastAsked := h.lastAsked
	h.mu.Unlock()
	if sameSeq {
		until := lastAsked.Add(h.timings.Gap)
		if now := time.Now(); until.After(now) {
			sleepUntil := until
			if deadline.Before(sleepUntil) {
				sleepUntil = deadline
			}
			time.Sleep(time.Until(sleepUntil))
		}
		if time.Now().Before(deadline) {
			waitBounded(h.ask(), deadline)
		}
		if h.known(host) {
			return "ok"
		}
	}
	h.mu.Lock()
	learned := !h.learnedAt.IsZero() || h.helperName != ""
	h.mu.Unlock()
	if learned {
		return "refused"
	}
	return "unknown"
}

func waitBounded(ch <-chan struct{}, deadline time.Time) {
	d := time.Until(deadline)
	if d <= 0 {
		return
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ch:
	case <-t.C:
	}
}

// Names returns a copy of currently known Tailscale host names.
func (h *HostNames) Names() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]string, 0, len(h.tsNames))
	for k := range h.tsNames {
		out = append(out, k)
	}
	return out
}

// Start begins background Tailscale host-name polling.
func (h *HostNames) Start() *HostNames {
	h.mu.Lock()
	if !h.stopped {
		h.mu.Unlock()
		return h
	}
	h.stopped = false
	stopCh := make(chan struct{})
	h.stopCh = stopCh
	h.mu.Unlock()

	go func() {
		retry := h.timings.Retry
		<-h.ask()
		for {
			h.mu.Lock()
			learned := h.learnedAt
			h.mu.Unlock()
			var delay time.Duration
			if !learned.IsZero() {
				delay = h.timings.Refresh - time.Since(learned)
				if delay < time.Second {
					delay = time.Second
				}
			} else {
				delay = retry
			}
			t := time.NewTimer(delay)
			select {
			case <-stopCh:
				t.Stop()
				return
			case <-t.C:
			}
			h.mu.Lock()
			need := h.learnedAt.IsZero() || time.Since(h.learnedAt) >= h.timings.Refresh
			h.mu.Unlock()
			if need {
				<-h.ask()
			}
			h.mu.Lock()
			if h.learnedAt.IsZero() {
				retry *= 2
				if retry > h.timings.RetryMax {
					retry = h.timings.RetryMax
				}
			} else {
				retry = h.timings.Retry
			}
			h.mu.Unlock()
		}
	}()
	return h
}

// Stop halts background polling.
func (h *HostNames) Stop() {
	h.mu.Lock()
	defer h.mu.Unlock()
	if !h.stopped && h.stopCh != nil {
		h.stopped = true
		close(h.stopCh)
	}
}
