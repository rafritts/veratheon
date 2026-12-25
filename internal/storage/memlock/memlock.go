// Package memlock is an in-memory storage.Lock for tests. Its clock is
// injected so a test can make holds lapse without sleeping, and it can be
// switched to unreachable to exercise the path where the caller carries on
// without the lock.
package memlock

import (
	"context"
	"sync"
	"time"

	"github.com/rafritts/veratheon/internal/obs"
	"github.com/rafritts/veratheon/internal/storage"
)

var _ storage.Lock = (*Lock)(nil)

type hold struct {
	holder      string
	until       time.Time
	wantedBy    string
	wantedUntil time.Time
}

// Lock is the in-memory lock. Safe for concurrent use.
type Lock struct {
	mu          sync.Mutex
	now         func() time.Time
	holds       map[string]hold
	unreachable bool
	takes       int
}

// New returns a lock that reads time from now; nil means time.Now.
func New(now func() time.Time) *Lock {
	if now == nil {
		now = time.Now
	}
	return &Lock{now: now, holds: map[string]hold{}}
}

// SetUnreachable makes every call fail with obs.LockUnreachable until it is
// switched back. Holds are kept, as a real lock's rows would be.
func (l *Lock) SetUnreachable(down bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.unreachable = down
}

// Holder reports who holds the lock on a workspace now, or "" for nobody.
func (l *Lock) Holder(workspaceID string) string {
	l.mu.Lock()
	defer l.mu.Unlock()
	h, ok := l.holds[workspaceID]
	if !ok || !l.now().Before(h.until) {
		return ""
	}
	return h.holder
}

func (l *Lock) check(ctx context.Context) error {
	if l.unreachable {
		return obs.E(obs.LockUnreachable, "memlock: switched to unreachable", nil)
	}
	if err := ctx.Err(); err != nil {
		return obs.E(obs.LockUnreachable, "memlock: context ended", err)
	}
	return nil
}

// Takes reports how many times Claim has been called, refused and failed
// calls included: each is a call to Supabase in production.
func (l *Lock) Takes() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.takes
}

// Wanted reports whom a workspace's lock is reserved for now, or "".
func (l *Lock) Wanted(workspaceID string) string {
	l.mu.Lock()
	defer l.mu.Unlock()
	h := l.holds[workspaceID]
	if !l.now().Before(h.wantedUntil) {
		return ""
	}
	return h.wantedBy
}

// Take is Claim without wanting, as a yes or no: for tests that set a
// lock up as held.
func (l *Lock) Take(ctx context.Context, workspaceID, holder string, d time.Duration) (bool, error) {
	got, err := l.Claim(ctx, workspaceID, holder, d, false)
	return got == holder, err
}

// Claim acquires or queues for the workspace lock for holder until now+d.
func (l *Lock) Claim(ctx context.Context, workspaceID, holder string, d time.Duration, want bool) (string, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.takes++
	if err := l.check(ctx); err != nil {
		return "", err
	}
	now := l.now()
	h, ok := l.holds[workspaceID]
	if !ok {
		l.holds[workspaceID] = hold{holder: holder, until: now.Add(d)}
		return holder, nil
	}
	live := now.Before(h.until)
	reservedForOther := now.Before(h.wantedUntil) && h.wantedBy != holder
	if (live && h.holder == holder) || (!live && !reservedForOther) {
		h.holder, h.until = holder, now.Add(d)
		if !reservedForOther {
			h.wantedBy, h.wantedUntil = "", time.Time{}
		}
		l.holds[workspaceID] = h
		return holder, nil
	}
	if want && !reservedForOther {
		h.wantedBy, h.wantedUntil = holder, now.Add(ReserveFor)
		l.holds[workspaceID] = h
	}
	if live {
		return h.holder, nil
	}
	return h.wantedBy, nil
}

// ReserveFor is how long a wanting claim reserves the lock, as in
// claim_lock.
const ReserveFor = 5 * time.Second

// Keep fails once the hold has lapsed, even if nobody took it since: a
// holder that let its hold lapse cannot know whether someone else came and
// went in between.
func (l *Lock) Keep(ctx context.Context, workspaceID, holder string, d time.Duration) (storage.Kept, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if err := l.check(ctx); err != nil {
		return "", err
	}
	now := l.now()
	h, ok := l.holds[workspaceID]
	if !ok || h.holder != holder || !now.Before(h.until) {
		return storage.KeptLost, nil
	}
	h.until = now.Add(d)
	l.holds[workspaceID] = h
	if now.Before(h.wantedUntil) && h.wantedBy != holder {
		return storage.KeptWanted, nil
	}
	return storage.KeptHeld, nil
}

// Release frees the lock if the caller holds it. A reservation stays.
func (l *Lock) Release(ctx context.Context, workspaceID, holder string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if err := l.check(ctx); err != nil {
		return err
	}
	if h, ok := l.holds[workspaceID]; ok && h.holder == holder && l.now().Before(h.until) {
		h.until = l.now()
		l.holds[workspaceID] = h
	}
	return nil
}

// Clock is a manual clock for New. It starts at a fixed instant and moves
// only when told to.
type Clock struct {
	mu sync.Mutex
	t  time.Time
}

// NewClock returns a clock reading start.
func NewClock(start time.Time) *Clock { return &Clock{t: start} }

func (c *Clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

// Advance moves the clock forward by d.
func (c *Clock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}
