package host

import (
	"context"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/storage"
)

// State is what Refresh found.
type State struct {
	Path   string // the local workspace.sqlite; always a complete file the store accepted at ETag
	ETag   string
	Exists bool // false: the store has no file for this workspace yet
	Stale  bool // the store could not be reached; this is the last copy seen
	Size   int64
}

// flight is one pull shared by every Refresh that arrives while it runs.
// It runs on its own goroutine so that one caller giving up does not fail
// the others; it is cancelled when the last of them gives up.
type flight struct {
	done    chan struct{}
	cancel  context.CancelFunc
	waiters int
	state   State
	err     error
}

// pullStart is the entry as it was when a pull began.
type pullStart struct {
	etag   string // empty when nothing is cached: an unconditional Get
	gen    uint64
	cached bool
}

// Refresh makes the local copy current with a conditional Get of
// current.sqlite. See State for the outcomes. The entry must be pinned.
//
// The time the caller spent here is added to the call in ctx as Pull, so the
// checkout should not add it again.
func (e *Entry) Refresh(ctx context.Context) (State, error) {
	start := time.Now()
	defer func() { obs.CallFrom(ctx).AddStorage(obs.Storage{Pull: time.Since(start)}) }()

	c := e.c
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return State{}, obs.E(obs.ShuttingDown, "refresh after the cache closed", nil)
	}
	if e.pins == 0 {
		c.mu.Unlock()
		return State{}, obs.E(obs.Internal, "refresh on an unpinned cache entry", nil)
	}
	e.lastUsed = c.cfg.Now()
	f := e.flight
	if f == nil {
		f = c.startFlightLocked(ctx, e)
	}
	f.waiters++
	c.mu.Unlock()

	select {
	case <-f.done:
		return f.state, f.err
	case <-ctx.Done():
		c.mu.Lock()
		f.waiters--
		if f.waiters == 0 {
			f.cancel()
			// A later Refresh starts afresh instead of joining a cancelled pull.
			if e.flight == f {
				e.flight = nil
			}
		}
		c.mu.Unlock()
		return State{}, obs.E(obs.Timeout, "refresh abandoned by its caller", ctx.Err())
	}
}

func (c *Cache) startFlightLocked(ctx context.Context, e *Entry) *flight {
	// The pull keeps the leader's values (its call, for logs) but not its
	// deadline: it belongs to every waiter.
	fctx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	f := &flight{done: make(chan struct{}), cancel: cancel}
	from := pullStart{gen: e.gen, cached: e.cached}
	if e.cached {
		from.etag = e.etag
	}
	e.flight = f
	e.pulls++
	c.flights[f] = struct{}{}
	c.wg.Add(1)
	go func() {
		defer c.wg.Done()
		st, err := c.pull(fctx, e, from)
		c.mu.Lock()
		f.state, f.err = st, err
		if e.flight == f {
			e.flight = nil
		}
		e.pulls--
		delete(c.flights, f)
		c.mu.Unlock()
		cancel()
		close(f.done)
	}()
	return f
}

func (c *Cache) pull(ctx context.Context, e *Entry, from pullStart) (State, error) {
	select {
	case c.slots <- struct{}{}:
	case <-ctx.Done():
		return State{}, obs.E(obs.Timeout, "wait for a pull slot", ctx.Err())
	}
	c.mu.Lock()
	c.pulling++
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		c.pulling--
		c.mu.Unlock()
		<-c.slots
	}()

	start := time.Now()
	w := &pullWriter{c: c, dir: e.dir}
	defer w.discard()
	obj, notModified, err := c.store.Get(ctx, storage.CurrentKey(e.id), from.etag, w)
	if err == nil && !notModified {
		err = w.finish()
	}
	switch {
	case err != nil:
		return c.pullFailed(ctx, e, from, err)
	case notModified:
		return c.current(e), nil
	case obj.ETag == "":
		return State{}, obs.E(obs.Internal, "store returned no etag for current.sqlite", nil)
	}

	if verr := c.cfg.Verify(w.path); verr != nil {
		err := obs.E(obs.WorkspaceDamaged, "check pulled workspace file", verr)
		obs.Fail(ctx, "pull workspace "+e.id, err)
		return State{}, err
	}

	c.mu.Lock()
	if e.gen != from.gen {
		// Someone installed or dropped the copy while this pull ran. That
		// copy is at least as recent as what the store held when this Get
		// was sent, so this download is not installed over it.
		st := e.stateLocked()
		c.mu.Unlock()
		return st, nil
	}
	c.inflight -= w.reserved
	w.reserved = 0
	err = e.installLocked(w.path, obj.ETag, w.n)
	st := e.stateLocked()
	victims := c.evictLocked(c.cfg.Now(), false)
	c.mu.Unlock()
	c.remove(victims)
	if err != nil {
		return State{}, err
	}
	obs.Event(ctx, "cache_pull",
		"workspace", e.id,
		"duration_ms", time.Since(start).Milliseconds(),
		"bytes", w.n,
		"cold", !from.cached,
	)
	return st, nil
}

func (c *Cache) pullFailed(ctx context.Context, e *Entry, from pullStart, err error) (State, error) {
	if ctx.Err() != nil {
		return State{}, obs.E(obs.Timeout, "pull abandoned", err)
	}
	switch obs.CodeOf(err) {
	case obs.NotFound:
		c.mu.Lock()
		defer c.mu.Unlock()
		if e.gen != from.gen {
			return e.stateLocked(), nil
		}
		if e.cached {
			if derr := e.dropLocked(); derr != nil {
				return State{}, derr
			}
		}
		return State{}, nil
	case obs.StoreUnreachable:
		c.mu.Lock()
		st := e.stateLocked()
		c.mu.Unlock()
		if !st.Exists {
			return State{}, obs.E(obs.StoreUnreachable, "pull current.sqlite", err)
		}
		// The call succeeds on the old copy, so this line is the only trace.
		obs.Fail(ctx, "pull workspace "+e.id, err)
		st.Stale = true
		return st, nil
	}
	return State{}, obs.E(obs.CodeOf(err), "pull current.sqlite", err)
}

func (c *Cache) current(e *Entry) State {
	c.mu.Lock()
	defer c.mu.Unlock()
	return e.stateLocked()
}
