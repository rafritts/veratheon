// Package turn takes and keeps one machine's turn at a workspace under
// storage.Lock. A turn may be taken without the lock, when the lock cannot
// be reached: the conditional upload is what keeps writes safe.
//
// While another machine holds the lock, the waiter is told who it is
// (Waiter.Held), so its work can be handed to that machine instead of
// waiting; and work that cannot be handed on reserves the lock (Waiter.Want),
// so the holder is told (Turn.Wanted) and lets go.
package turn

import (
	"context"
	"sync"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/storage"
)

// Taker takes turns for one holder.
type Taker struct {
	Lock   storage.Lock // nil: every turn is taken without the lock
	Holder string
	Hold   time.Duration // how long one hold lasts if not kept
	// KeepEvery is how often a held turn is kept, which is also how soon
	// it learns that another waits for it. Zero: Hold/3.
	KeepEvery time.Duration
	Wait      time.Duration // how long Take waits for another holder to let go
	// Stopped is the code Take fails with when ctx ends during the wait:
	// obs.ShuttingDown for a context that ends at shutdown, obs.Timeout for
	// a caller's.
	Stopped obs.Code
}

// Waiter is what waits for the lock. Take asks it before each claim and
// tells it after each refusal.
type Waiter interface {
	// Want reports whether some of the waiting work needs the lock here,
	// because it cannot be handed to the holder. The claim then reserves
	// the lock.
	Want() bool
	// Held is told whom the lock is held (or reserved) for after a refused
	// claim. It hands on what it can, and returns false when nothing is
	// left waiting here: Take then ends with obs.WorkspaceElsewhere.
	Held(holder string) bool
}

// alwaysWait is the Waiter of work that can only be done here.
type alwaysWait struct{}

func (alwaysWait) Want() bool       { return true }
func (alwaysWait) Held(string) bool { return true }

// Turn is a taken turn. Release it exactly once.
type Turn struct {
	t           Taker
	workspaceID string
	// Skipped: the lock was unreachable, and the turn proceeds without it.
	Skipped bool
	// Waited is how long taking the turn took.
	Waited time.Duration
	// Wanted is closed once the lock is found reserved for someone else
	// while this turn holds it: the holder should let go once its current
	// work is in.
	Wanted <-chan struct{}

	wanted chan struct{}
	stop   chan struct{}
	done   sync.WaitGroup
}

// Take waits up to Wait for the lock. w nil means the work can only be
// done here. It returns obs.WorkspaceBusy when another holder keeps the
// lock for the whole wait, and obs.WorkspaceElsewhere when w has handed
// everything on.
func (t Taker) Take(ctx context.Context, workspaceID string, w Waiter) (*Turn, error) {
	if w == nil {
		w = alwaysWait{}
	}
	wanted := make(chan struct{})
	h := &Turn{t: t, workspaceID: workspaceID, stop: make(chan struct{}), wanted: wanted, Wanted: wanted}
	if t.Lock == nil {
		h.Skipped = true
		return h, nil
	}
	start := time.Now()
	deadline := start.Add(t.Wait)
	pause := 100 * time.Millisecond
	for {
		holder, err := t.Lock.Claim(ctx, workspaceID, t.Holder, t.Hold, w.Want())
		if err != nil {
			obs.Event(ctx, "lock_skipped", "workspace", workspaceID, "code", string(obs.CodeOf(err)))
			h.Skipped = true
			h.Waited = time.Since(start)
			return h, nil
		}
		if holder == t.Holder {
			h.Waited = time.Since(start)
			h.done.Add(1)
			go h.keep()
			return h, nil
		}
		if !w.Held(holder) {
			return nil, obs.E(obs.WorkspaceElsewhere, "another machine holds the workspace; the work was handed to it", nil)
		}
		if time.Now().Add(pause).After(deadline) {
			obs.Event(ctx, "lock_wait_timed_out", "workspace", workspaceID)
			return nil, obs.E(obs.WorkspaceBusy, "another holder kept the workspace for the whole wait", nil)
		}
		select {
		case <-time.After(pause):
		case <-ctx.Done():
			return nil, obs.E(t.Stopped, "stopped while waiting for the lock", ctx.Err())
		}
		// A waiter's reservation lasts a few seconds and is renewed by each
		// claim, so the wait between claims stays well inside it.
		pause = min(pause*2, 500*time.Millisecond)
	}
}

// keep extends the hold until Release and watches for a waiter. Losing the
// hold is logged and otherwise ignored: whoever took it will win or lose
// at the upload.
func (h *Turn) keep() {
	defer h.done.Done()
	every := h.t.KeepEvery
	if every <= 0 {
		every = h.t.Hold / 3
	}
	tick := time.NewTicker(every)
	defer tick.Stop()
	told := false
	for {
		select {
		case <-h.stop:
			return
		case <-tick.C:
			ctx, cancel := context.WithTimeout(context.Background(), every)
			kept, err := h.t.Lock.Keep(ctx, h.workspaceID, h.t.Holder, h.t.Hold)
			cancel()
			switch {
			case err != nil || kept == storage.KeptLost:
				obs.Event(context.Background(), "lock_hold_lost", "workspace", h.workspaceID, "holder", h.t.Holder, "unreachable", err != nil)
			case kept == storage.KeptWanted && !told:
				told = true
				close(h.wanted)
			}
		}
	}
}

// Release lets the lock go. It uses its own short deadline so that it still
// happens during shutdown.
func (h *Turn) Release() {
	if h.Skipped {
		return
	}
	close(h.stop)
	h.done.Wait()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := h.t.Lock.Release(ctx, h.workspaceID, h.t.Holder); err != nil {
		obs.Event(ctx, "lock_release_failed", "workspace", h.workspaceID)
	}
}
