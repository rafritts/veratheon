package checkout

import (
	"context"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/host"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/turn"
)

// job is one write waiting for an accepted upload.
type job struct {
	ctx  context.Context
	fn   WriteFunc
	done chan error // buffered; receives exactly once

	// stay: the work cannot be handed to another machine (the service's
	// own upgrade, shared by every read waiting for it).
	stay bool

	// Set while a group is being built; reset when the group is redone.
	err       error
	applied   bool
	wantsMark bool
}

func (j *job) finish(err error) { j.done <- err }

// queue is the writes waiting for one workspace. A queue exists only while
// its runner does; both are guarded by Manager.mu.
type queue struct {
	waiting []*job
	signal  chan struct{} // capacity 1; a write arrived or the manager is closing
	stopped chan struct{} // closed when the runner has finished and let go of the lock
	// after is the workspace's previous runner, still letting go when this
	// queue was made. This runner starts only once it has stopped: both
	// take the lock under the machine's one holder name, so the old one's
	// release would otherwise free the lock under the new one.
	after *queue
}

func (q *queue) wake() {
	select {
	case q.signal <- struct{}{}:
	default:
	}
}

// enqueue adds a job and starts the workspace's runner if it has none.
func (m *Manager) enqueue(workspaceID string, j *job) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closing {
		return obs.E(obs.ShuttingDown, "not accepting writes", nil)
	}
	q, ok := m.queues[workspaceID]
	if !ok {
		q = &queue{signal: make(chan struct{}, 1), stopped: make(chan struct{}), after: m.ending[workspaceID]}
		m.queues[workspaceID] = q
		m.runners.Add(1)
		go m.run(workspaceID, q)
	}
	q.waiting = append(q.waiting, j)
	q.wake()
	return nil
}

// take removes up to GroupLimit waiting jobs. When there are none and the
// runner should stop, it removes the queue under the same lock, so a write
// can never be added to a queue whose runner has gone. A draining machine's
// runner stops as soon as nothing waits: it keeps no lock for a burst.
func (m *Manager) take(workspaceID string, q *queue, stopIfEmpty bool) (batch []*job, stopped bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(q.waiting) == 0 {
		if stopIfEmpty || m.closing || m.draining {
			m.forget(workspaceID, q)
			return nil, true
		}
		return nil, false
	}
	n := min(len(q.waiting), m.cfg.GroupLimit)
	batch = append(batch, q.waiting[:n]...)
	q.waiting = q.waiting[n:]
	return batch, false
}

// forget removes q from the queues if it is still the workspace's queue,
// and records it as ending until its runner has stopped. Call with m.mu
// held.
func (m *Manager) forget(workspaceID string, q *queue) {
	if m.queues[workspaceID] == q {
		delete(m.queues, workspaceID)
		m.ending[workspaceID] = q
	}
}

// ended is called by q's runner once it has let go of the lock.
func (m *Manager) ended(workspaceID string, q *queue) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.ending[workspaceID] == q {
		delete(m.ending, workspaceID)
	}
}

// drain fails every waiting job with err and removes the queue.
func (m *Manager) drain(workspaceID string, q *queue, err error) {
	m.mu.Lock()
	waiting := q.waiting
	q.waiting = nil
	m.forget(workspaceID, q)
	m.mu.Unlock()
	for _, j := range waiting {
		j.finish(err)
	}
}

// run is one workspace's runner. It takes the lock, uploads groups of
// writes until none arrive for IdleHold, and then lets go; after a group
// that uploaded nothing it lets go as soon as no write waits. When another
// machine holds the lock, the waiting writes that can be are handed to it
// (waiter.Held) rather than waiting here. When another waits for the lock
// with work that cannot be handed on, the runner lets go once its current
// group is in and takes its turn again after it.
func (m *Manager) run(workspaceID string, q *queue) {
	defer m.runners.Done()
	defer m.ended(workspaceID, q)
	defer close(q.stopped)
	ctx := m.base
	if q.after != nil {
		<-q.after.stopped
	}

	// The cached file is pinned by each group, not by the runner: while the
	// runner only waits for a burst it holds the lock, not the file, and the
	// cache may remove the file to keep to its budget.
	if err := host.CheckID(workspaceID); err != nil {
		m.drain(workspaceID, q, err)
		return
	}
	for {
		t, err := m.turns.Take(ctx, workspaceID, waiter{m: m, workspaceID: workspaceID, q: q})
		if err != nil {
			m.drain(workspaceID, q, err)
			return
		}
		stopped := m.serve(ctx, workspaceID, q, t)
		t.Release()
		if stopped {
			return
		}
		obs.Event(ctx, "lock_let_go_for_waiter", "workspace", workspaceID)
	}
}

// serve runs groups for as long as the turn lasts. It returns true when
// the runner is done (the queue is removed), false when it let go of the
// turn because another waits for it while writes still wait here.
func (m *Manager) serve(ctx context.Context, workspaceID string, q *queue, t *turn.Turn) (stopped bool) {
	// The lock wait is charged to the first group only, not again on every
	// later group of the turn.
	lockWait := t.Waited

	// idle: the last group uploaded nothing (a take that found nothing, a
	// quiet refusal). Such a group leaves no burst worth keeping the lock
	// for, so the runner lets go at once unless more writes wait: a bot
	// asking again every few seconds must not keep other machines' writes
	// waiting on the lock between its asks.
	idle := false
	for {
		select {
		case <-t.Wanted:
			return m.stopIfEmpty(workspaceID, q)
		default:
		}
		batch, stopped := m.take(workspaceID, q, idle)
		if stopped {
			return true
		}
		if batch == nil {
			linger := time.NewTimer(m.cfg.IdleHold)
			select {
			case <-q.signal:
				linger.Stop()
				continue
			case <-t.Wanted:
				linger.Stop()
				return m.stopIfEmpty(workspaceID, q)
			case <-linger.C:
			}
			if batch, stopped = m.take(workspaceID, q, true); stopped {
				return true
			}
		}
		g := &group{m: m, workspaceID: workspaceID, jobs: batch, lockWait: lockWait, lockSkipped: t.Skipped}
		lockWait = 0
		idle = g.commit(ctx)
	}
}

// stopIfEmpty removes the queue and reports true when nothing waits in it.
func (m *Manager) stopIfEmpty(workspaceID string, q *queue) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(q.waiting) > 0 {
		return false
	}
	m.forget(workspaceID, q)
	return true
}

// waiter is a runner's turn.Waiter: the writes waiting in its queue.
type waiter struct {
	m           *Manager
	workspaceID string
	q           *queue
}

// Want: some waiting write must be served here. With no Elsewhere every
// write must.
func (w waiter) Want() bool {
	w.m.mu.Lock()
	defer w.m.mu.Unlock()
	for _, j := range w.q.waiting {
		if !w.m.sendable(j) {
			return true
		}
	}
	return false
}

// Held hands every waiting write that can be sent to the holder there, and
// answers each with obs.WorkspaceElsewhere: its caller is sent to the
// holder, which runs the call afresh. Nothing of it was applied here.
func (w waiter) Held(holder string) bool {
	w.m.mu.Lock()
	defer w.m.mu.Unlock()
	if e := w.m.cfg.Elsewhere; e != nil {
		var kept []*job
		for _, j := range w.q.waiting {
			if w.m.sendable(j) && e.Send(j.ctx, holder) {
				j.finish(obs.E(obs.WorkspaceElsewhere, "another machine holds the workspace; the call is sent there", nil))
				continue
			}
			kept = append(kept, j)
		}
		w.q.waiting = kept
	}
	if len(w.q.waiting) == 0 {
		w.m.forget(w.workspaceID, w.q)
		return false
	}
	return true
}

func (m *Manager) sendable(j *job) bool {
	return !j.stay && m.cfg.Elsewhere != nil && m.cfg.Elsewhere.Sendable(j.ctx)
}
