package peers

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"sync"
	"time"
)

type peerRecord struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Color       string `json:"color,omitempty"`
	Origin      string `json:"origin"`
	Source      string `json:"source"`
	LastSeen    int64  `json:"lastSeen"`
	Interface   int    `json:"interface"`
	Build       string `json:"build"`
	CommittedAt int64  `json:"committedAt,omitempty"`
	CloudLinked *bool  `json:"cloudLinked,omitempty"`
	reachable   bool
	savedSeen   int64
}

type manualState struct {
	Origin    string `json:"origin"`
	Reachable bool   `json:"reachable"`
	LastSeen  *int64 `json:"lastSeen"`
	Error     string `json:"error,omitempty"`
}

type peersDisk struct {
	Manual []string     `json:"manual"`
	Hidden []string     `json:"hidden"`
	Known  []peerRecord `json:"known"`
}

// ManagerConfig configures a peer Manager.
type ManagerConfig struct {
	ConfigDir string
	HostID    string
	Port      int
	Fixed     []string
	HasFixed  bool
	Timings   Timings
	Client    *http.Client
	Status    func() *TailscaleStatusData
}

// Manager discovers, probes, caches, and vouches for trusted peer hosts.
type Manager struct {
	mu           sync.Mutex
	dir          string
	hostID       string
	port         int
	hasFixed     bool
	fixedSet     map[string]bool
	timings      Timings
	client       *http.Client
	statusFn     func() *TailscaleStatusData
	persistEvery int64

	peers        map[string]*peerRecord
	manual       []string
	hidden       []string
	manualStatus map[string]*manualState
	tsVouched    map[string]bool
	tsVouchedAt  time.Time
	tsSelf       string
	vouchTried   bool
	vouchCh      chan struct{}

	inflight    chan struct{}
	lastDemand  time.Time
	lastRefresh int64
	lastMissed  bool
	written     string

	stopCh  chan struct{}
	stopped bool
}

// NewManager constructs a peer Manager and loads persisted peers.json from cfg.ConfigDir.
func NewManager(cfg ManagerConfig) *Manager {
	t := cfg.Timings
	def := DefaultTimings()
	if t.Refresh == 0 {
		t.Refresh = def.Refresh
	}
	if t.Timeout == 0 {
		t.Timeout = def.Timeout
	}
	if t.Drop == 0 {
		t.Drop = def.Drop
	}
	if t.Trust == 0 {
		t.Trust = t.Drop
	}
	if t.Grace == 0 {
		t.Grace = t.Refresh*2 + 30*time.Second
	}
	if t.DemandGap == 0 {
		t.DemandGap = def.DemandGap
	}
	if t.Retry == 0 {
		t.Retry = def.Retry
	}
	if t.RetryFor == 0 {
		t.RetryFor = def.RetryFor
	}
	fixedSet := map[string]bool{}
	for _, f := range cfg.Fixed {
		if n := NormaliseOrigin(f, cfg.Port); n != "" {
			fixedSet[n] = true
		}
	}
	pe := int64(t.Trust/time.Millisecond) / 4
	if pe < 1 {
		pe = 1
	}
	if pe > 3600_000 {
		pe = 3600_000
	}
	m := &Manager{
		dir:          cfg.ConfigDir,
		hostID:       cfg.HostID,
		port:         cfg.Port,
		hasFixed:     cfg.HasFixed,
		fixedSet:     fixedSet,
		timings:      t,
		client:       cfg.Client,
		statusFn:     cfg.Status,
		persistEvery: pe,
		peers:        map[string]*peerRecord{},
		manualStatus: map[string]*manualState{},
		tsVouched:    map[string]bool{},
		vouchCh:      make(chan struct{}),
		stopped:      true,
	}
	m.loadDisk()
	return m
}

type candidate struct {
	origin string
	source string
}

func (m *Manager) candidates() []candidate {
	var out []candidate
	seen := map[string]bool{}
	add := func(origin, src string) {
		if origin != "" && !seen[origin] {
			seen[origin] = true
			out = append(out, candidate{origin: origin, source: src})
		}
	}
	if m.hasFixed {
		for o := range m.fixedSet {
			add(o, "fixed")
		}
	} else if m.statusFn != nil {
		st := m.statusFn()
		if owned := TailscaleOwned(st); owned != nil {
			selfOrigin := TailscaleSelfOrigin(st, m.port)
			vouched := map[string]bool{}
			for _, o := range owned {
				if orig := NormaliseOrigin("https://"+o.DNS+":"+strconv.Itoa(m.port), 0); orig != "" {
					vouched[orig] = true
					if o.Online {
						add(orig, "tailscale")
					}
				}
			}
			m.mu.Lock()
			if selfOrigin != "" {
				m.tsSelf = selfOrigin
			}
			m.tsVouched = vouched
			m.tsVouchedAt = time.Now()
			m.mu.Unlock()
		}
	}
	m.mu.Lock()
	m.vouchDoneLocked()
	manual := append([]string(nil), m.manual...)
	m.mu.Unlock()
	for _, o := range manual {
		add(o, "manual")
	}
	return out
}

func (m *Manager) refreshNow() {
	cands := m.candidates()
	type probeResult struct {
		cand     candidate
		info     *BuildReply
		errMsg   string
		definite bool
	}
	results := make([]probeResult, len(cands))
	var wg sync.WaitGroup
	for i, c := range cands {
		wg.Add(1)
		go func(idx int, cand candidate) {
			defer wg.Done()
			info, err := Probe(context.Background(), cand.origin, m.timings.Timeout, m.client)
			if err != nil {
				var pe *probeError
				def := false
				if errors.As(err, &pe) {
					def = pe.definite
				}
				results[idx] = probeResult{cand: cand, errMsg: err.Error(), definite: def}
				return
			}
			results[idx] = probeResult{cand: cand, info: &info}
		}(i, c)
	}
	wg.Wait()

	now := time.Now().UnixMilli()
	m.mu.Lock()
	defer m.mu.Unlock()

	seen := map[string]bool{}
	candOrigins := map[string]bool{}
	m.lastMissed = false
	for _, r := range results {
		if r.cand.source == "manual" && !sliceHas(m.manual, r.cand.origin) {
			continue
		}
		candOrigins[r.cand.origin] = true
		if r.cand.source == "manual" {
			prev := m.manualStatus[r.cand.origin]
			ms := &manualState{Origin: r.cand.origin, Reachable: r.info != nil}
			if r.info != nil {
				n := now
				ms.LastSeen = &n
			} else {
				if prev != nil {
					ms.LastSeen = prev.LastSeen
				}
				ms.Error = r.errMsg
			}
			m.manualStatus[r.cand.origin] = ms
		}
		if r.info == nil {
			if r.definite {
				m.refuteLocked(r.cand.origin, "")
			} else {
				m.lastMissed = true
			}
			continue
		}
		unless := r.info.ID
		if r.info.ID == m.hostID {
			unless = ""
		}
		m.refuteLocked(r.cand.origin, unless)
		if r.info.ID == m.hostID || seen[r.info.ID] {
			continue
		}
		seen[r.info.ID] = true
		prev := m.peers[r.info.ID]
		saved := now
		if prev != nil && prev.Origin == r.cand.origin && now-prev.savedSeen < m.persistEvery {
			saved = prev.savedSeen
		}
		m.peers[r.info.ID] = &peerRecord{
			ID:          r.info.ID,
			Name:        r.info.Name,
			Color:       r.info.Color,
			Origin:      r.cand.origin,
			Source:      r.cand.source,
			LastSeen:    now,
			Interface:   r.info.Interface,
			Build:       r.info.Build,
			CommittedAt: r.info.CommittedAt,
			CloudLinked: r.info.CloudLinked,
			reachable:   true,
			savedSeen:   saved,
		}
	}
	dropMS := int64(m.timings.Drop / time.Millisecond)
	for id, p := range m.peers {
		if seen[id] {
			continue
		}
		p.reachable = false
		if now-p.LastSeen > dropMS {
			delete(m.peers, id)
		}
	}
	for o := range m.manualStatus {
		if !candOrigins[o] {
			delete(m.manualStatus, o)
		}
	}
	m.lastRefresh = now
	m.persistLocked()
}

// Refresh probes all candidates (coalescing concurrent calls unless fresh is true).
func (m *Manager) Refresh(fresh bool) {
	m.mu.Lock()
	if fresh && m.inflight != nil {
		ch := m.inflight
		m.mu.Unlock()
		<-ch
		m.Refresh(false)
		return
	}
	if m.inflight != nil {
		ch := m.inflight
		m.mu.Unlock()
		<-ch
		return
	}
	ch := make(chan struct{})
	m.inflight = ch
	m.mu.Unlock()

	defer func() {
		m.mu.Lock()
		m.vouchDoneLocked()
		m.inflight = nil
		m.mu.Unlock()
		close(ch)
	}()
	m.refreshNow()
}

// RefreshOnDemand triggers a rate-limited refresh for an unknown request origin.
func (m *Manager) RefreshOnDemand() {
	m.mu.Lock()
	if m.inflight != nil {
		ch := m.inflight
		m.mu.Unlock()
		<-ch
		return
	}
	if time.Since(m.lastDemand) < m.timings.DemandGap {
		m.mu.Unlock()
		return
	}
	m.lastDemand = time.Now()
	m.mu.Unlock()
	m.Refresh(false)
}

// WhenVouched waits up to timeout for the first vouching cycle after startup.
func (m *Manager) WhenVouched(timeout time.Duration) {
	if timeout <= 0 {
		timeout = 6 * time.Second
	}
	t := time.NewTimer(timeout)
	defer t.Stop()
	select {
	case <-m.vouchCh:
	case <-t.C:
	}
}

// Start begins periodic peer refresh and startup backoff retries.
func (m *Manager) Start() *Manager {
	m.mu.Lock()
	if !m.stopped {
		m.mu.Unlock()
		return m
	}
	m.stopped = false
	stopCh := make(chan struct{})
	m.stopCh = stopCh
	m.mu.Unlock()

	go func() {
		began := time.Now()
		m.Refresh(false)
		delay := m.timings.Retry
		for {
			m.mu.Lock()
			missed := m.lastMissed
			m.mu.Unlock()
			if !missed || delay >= m.timings.Refresh || time.Since(began)+delay > m.timings.RetryFor {
				break
			}
			t := time.NewTimer(delay)
			select {
			case <-stopCh:
				t.Stop()
				return
			case <-t.C:
			}
			m.Refresh(false)
			delay *= 2
		}
	}()
	go func() {
		tk := time.NewTicker(m.timings.Refresh)
		defer tk.Stop()
		for {
			select {
			case <-stopCh:
				return
			case <-tk.C:
				m.Refresh(false)
			}
		}
	}()
	return m
}

// Stop halts background peer refresh timers.
func (m *Manager) Stop() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.stopped && m.stopCh != nil {
		m.stopped = true
		close(m.stopCh)
	}
}
