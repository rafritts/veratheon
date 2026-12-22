package memstore

import (
	"context"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

// Op names one ObjectStore method, for aiming faults at it.
type Op string

const (
	OpGet     Op = "get"
	OpPut     Op = "put"
	OpHead    Op = "head"
	OpCopy    Op = "copy"
	OpList    Op = "list"
	OpDelete  Op = "delete"
	OpSignGet Op = "sign_get"
)

// Call is what a hook set with OnCall sees. It is passed once before the
// operation runs (After false) and once when it returns (After true, with
// Err set to what the caller gets).
type Call struct {
	Op    Op
	Key   string // the destination for Copy, the prefix for List
	Src   string // Copy only
	After bool
	Err   error
}

// fault is one queued outcome for the next call of an Op. A lost reply has
// code StoreUnreachable and lost set: the operation takes effect first.
type fault struct {
	code obs.Code
	lost bool
}

// Fail makes the next n calls of op fail with code without changing the
// store.
func (s *Store) Fail(op Op, n int, code obs.Code) {
	s.queue(op, n, fault{code: code})
}

// LoseReply makes the next n calls of op take effect and then fail with
// obs.StoreUnreachable, as when the store did the work but the reply never
// arrived. On Put this is the case the checkout must not mistake for a
// refusal.
func (s *Store) LoseReply(op Op, n int) {
	s.queue(op, n, fault{code: obs.StoreUnreachable, lost: true})
}

// Delay makes every call of op wait d before it runs. A context that ends
// during the wait fails the call with obs.StoreUnreachable, the way a
// timeout against a real store does. Zero removes the delay.
func (s *Store) Delay(op Op, d time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.delay[op] = d
}

// OnCall sets fn to run before and after every operation, outside the
// store's lock, so it may call the store itself (to slip in another writer,
// say). Calls made from fn run fn again; guard against recursion in fn.
// Nil removes the hook.
func (s *Store) OnCall(fn func(Call)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.hook = fn
}

// Count reports how many times op has been called, faulted calls included.
// It lets a test assert that nothing retried behind its back.
func (s *Store) Count(op Op) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.count[op]
}

// Heal drops every queued fault, delay and hook.
func (s *Store) Heal() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.faults = map[Op][]fault{}
	s.delay = map[Op]time.Duration{}
	s.hook = nil
}

func (s *Store) queue(op Op, n int, f fault) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for range n {
		s.faults[op] = append(s.faults[op], f)
	}
}

// begin runs the before-hook and the delay, and takes the next queued fault
// for op. A non-nil error means the call fails now without touching the
// store.
func (s *Store) begin(ctx context.Context, c Call) (lost bool, err error) {
	s.mu.Lock()
	s.count[c.Op]++
	hook, d := s.hook, s.delay[c.Op]
	s.mu.Unlock()

	if hook != nil {
		hook(c)
	}
	if d > 0 {
		t := time.NewTimer(d)
		defer t.Stop()
		select {
		case <-t.C:
		case <-ctx.Done():
			return false, obs.E(obs.StoreUnreachable, "memstore: context ended during delay", ctx.Err())
		}
	}
	if err := ctx.Err(); err != nil {
		return false, obs.E(obs.StoreUnreachable, "memstore: context ended", err)
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	q := s.faults[c.Op]
	if len(q) == 0 {
		return false, nil
	}
	f := q[0]
	s.faults[c.Op] = q[1:]
	if f.lost {
		return true, nil
	}
	return false, obs.Ef(f.code, nil, "memstore: injected fault on %s", c.Op)
}

// end applies a lost reply and runs the after-hook.
func (s *Store) end(c Call, lost bool, err error) error {
	if lost && err == nil {
		err = obs.Ef(obs.StoreUnreachable, nil, "memstore: injected lost reply on %s", c.Op)
	}
	s.mu.Lock()
	hook := s.hook
	s.mu.Unlock()
	if hook != nil {
		c.After, c.Err = true, err
		hook(c)
	}
	return err
}
