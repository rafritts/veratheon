package plans

import (
	"context"
	"sync"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/supabase"
)

// Source answers what a workspace's plan, caps and status are:
// supabase.Client.
type Source interface {
	PlanStatus(ctx context.Context, workspaceID string) (supabase.PlanStatus, error)
}

// Config sets up a Book. Zero values take the defaults.
type Config struct {
	Source Source // required
	// Refresh is how old an answer may be before it is asked again;
	// default 5 minutes ("every few minutes", VERATHEON_SUPABASE.md §5).
	Refresh time.Duration
	// Retry is how long after Supabase failed to answer it is not asked
	// again for that workspace; default 30 seconds. Calls meanwhile use
	// what is known without waiting.
	Retry time.Duration
	// Default are the caps of a workspace with no plan. Zero is no cap.
	Default supabase.Caps
	// PastDueGrace is how long after payment starts failing bots keep
	// writing; default 14 days. The design names a grace period and no
	// length.
	PastDueGrace time.Duration
	Now          func() time.Time
}

// Book is the machine's knowledge of every workspace's account. It is safe
// for concurrent use.
type Book struct {
	cfg Config

	mu      sync.Mutex
	entries map[string]*entry
	wg      sync.WaitGroup
}

type entry struct {
	answer   Answer
	fetched  time.Time // when Supabase was last asked successfully, or the file read
	retryAt  time.Time // not asked again before this, after a failure
	inflight bool
}

// New makes a Book.
func New(cfg Config) *Book {
	if cfg.Refresh == 0 {
		cfg.Refresh = 5 * time.Minute
	}
	if cfg.Retry == 0 {
		cfg.Retry = 30 * time.Second
	}
	if cfg.PastDueGrace == 0 {
		cfg.PastDueGrace = 14 * 24 * time.Hour
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	return &Book{cfg: cfg, entries: map[string]*entry{}}
}

// Get returns what is known of a workspace's account. A fresh answer is
// returned as it is. A stale one is returned at once and refreshed in the
// background. With nothing known, Supabase is asked now, unless it failed
// to answer for this workspace within Retry. obs.WorkspaceNotFound means
// Supabase has no such workspace; no other error is returned: an
// unreachable Supabase gives the last answer, or an unknown one.
func (b *Book) Get(ctx context.Context, workspaceID string) (Answer, error) {
	now := b.cfg.Now()
	b.mu.Lock()
	e := b.entries[workspaceID]
	switch {
	case e != nil && e.answer.Known && now.Sub(e.fetched) < b.cfg.Refresh:
		a := e.answer
		b.mu.Unlock()
		return a, nil
	case e != nil && e.answer.Known:
		if !e.inflight && !now.Before(e.retryAt) {
			e.inflight = true
			b.wg.Add(1)
			go b.refresh(workspaceID)
		}
		a := e.answer
		b.mu.Unlock()
		return a, nil
	case e != nil && now.Before(e.retryAt):
		b.mu.Unlock()
		return Answer{}, nil
	}
	b.mu.Unlock()
	return b.fetch(ctx, workspaceID)
}

// Cached returns what is in memory, without asking anyone.
func (b *Book) Cached(workspaceID string) Answer {
	b.mu.Lock()
	defer b.mu.Unlock()
	if e := b.entries[workspaceID]; e != nil {
		return e.answer
	}
	return Answer{}
}

// Forget drops what is known of a workspace, as after its purge.
func (b *Book) Forget(workspaceID string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.entries, workspaceID)
}

// Wait returns when no background refresh is running.
func (b *Book) Wait() { b.wg.Wait() }

func (b *Book) refresh(workspaceID string) {
	defer b.wg.Done()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_, _ = b.fetch(ctx, workspaceID)
}

func (b *Book) fetch(ctx context.Context, workspaceID string) (Answer, error) {
	ps, err := b.cfg.Source.PlanStatus(ctx, workspaceID)
	now := b.cfg.Now()
	b.mu.Lock()
	defer b.mu.Unlock()
	e := b.entries[workspaceID]
	if e == nil {
		e = &entry{}
		b.entries[workspaceID] = e
	}
	e.inflight = false
	switch obs.CodeOf(err) {
	case obs.OK:
		e.answer, e.fetched, e.retryAt = answerOf(ps, now), now, time.Time{}
		return e.answer, nil
	case obs.WorkspaceNotFound:
		delete(b.entries, workspaceID)
		return Answer{}, err
	default:
		// Unreachable, or answered wrongly: keep what is known and leave
		// Supabase alone for a while. The failure is logged once here, not
		// on every call.
		e.retryAt = now.Add(b.cfg.Retry)
		obs.Fail(ctx, "plan status of "+workspaceID, err)
		return e.answer, nil
	}
}

// seed records an answer read from the workspace file, when nothing newer
// is in memory.
func (b *Book) seed(workspaceID string, a Answer) {
	b.mu.Lock()
	defer b.mu.Unlock()
	e := b.entries[workspaceID]
	if e == nil {
		e = &entry{}
		b.entries[workspaceID] = e
	}
	if e.answer.Known && !e.answer.CheckedAt.Before(a.CheckedAt) {
		return
	}
	a.Known = true
	e.answer = a
	// Treated as old, so the next Get asks Supabase when it may.
	e.fetched = time.Time{}
}
