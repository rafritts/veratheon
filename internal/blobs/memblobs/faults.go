package memblobs

import (
	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

// Op names one Store method, for aiming faults at it.
type Op string

const (
	OpSignPut Op = "sign_put"
	OpSignGet Op = "sign_get"
	OpPut     Op = "put"
	OpGet     Op = "get"
	OpHead    Op = "head"
	OpCopy    Op = "copy"
	OpDelete  Op = "delete"
	OpList    Op = "list"
)

// Fail makes the next n calls of op fail with code without changing the
// store.
func (s *Store) Fail(op Op, n int, code obs.Code) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := 0; i < n; i++ {
		s.faults[op] = append(s.faults[op], code)
	}
}

// Count reports how many times op has been called, faulted calls included.
func (s *Store) Count(op Op) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.count[op]
}

// begin counts a call and returns its queued fault, if any.
func (s *Store) begin(op Op) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.count[op]++
	q := s.faults[op]
	if len(q) == 0 {
		return nil
	}
	s.faults[op] = q[1:]
	return obs.E(q[0], "memblobs: injected fault", nil)
}
