package queue_test

import (
	"testing"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb/verbtest"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

// A bot took for 24h on a queue whose lease was 30
// minutes. The queue's lease is the most one take or extend may ask for
// unless it sets lease_max; a manager is held to it too, and receipts say
// which is which.
func TestTheQueuesLeaseCapsEveryTakeAndExtend(t *testing.T) {
	s := newScene(t)
	s.line()
	for _, c := range []string{"Hooli", "Initech"} {
		s.must(s.sales, "add", verb.Args{"queue": "research", "payload": c})
	}
	over := s.do(s.scout, "take", verb.Args{"queue": "research", "lease": "24h", "request_id": "a"})
	verbtest.Want(t, over, obs.BadRequest)
	has(t, over.Render(), "lease=24h is over what one take on research may ask for: 30 minutes (its lease; no lease_max is set)",
		"queue op=take queue=research n=1 lease=30m request_id=<new>")
	verbtest.Want(t, s.do(s.keeper, "take", verb.Args{"queue": "research", "lease": "2h", "request_id": "k"}), obs.BadRequest)

	took := s.must(s.scout, "take", verb.Args{"queue": "research", "lease": "10m", "request_id": "b"}).Render()
	has(t, took, "lease: 10 minutes, as asked; at most 30 minutes (its lease; no lease_max set)")
	verbtest.Want(t, s.do(s.scout, "extend", verb.Args{"id": "1", "lease": "1h"}), obs.BadRequest)

	verbtest.Want(t, s.do(s.keeper, "change", verb.Args{"queue": "research", "lease_max": "10m"}), obs.BadRequest)
	changed := s.must(s.keeper, "change", verb.Args{"queue": "research", "lease_max": "4h"}).Render()
	has(t, changed, "most one take or extend may ask for 30 minutes → 4 hours (its lease_max)")
	has(t, s.must(s.scout, "extend", verb.Args{"id": "1", "lease": "3h"}).Render(), "lease: 3 hours, as asked; at most 4 hours (its lease_max), from now")
	has(t, s.must(s.writer, "take", verb.Args{"queue": "research", "request_id": "c"}).Render(),
		"lease: 30 minutes, the queue's lease; lease= may ask for up to 4 hours (its lease_max)")
	has(t, s.must(s.writer, "read", verb.Args{"queue": "research"}).Render(), "lease 30 minutes, at most 4 hours per take or extend (its lease_max)")
	s.must(s.keeper, "change", verb.Args{"queue": "research", "lease_max": "none"})
	verbtest.Want(t, s.do(s.scout, "extend", verb.Args{"id": "1", "lease": "3h"}), obs.BadRequest)
}

// queue op=create lease=5m lease_max=5m answered "(no
// lease_max set)". It is stored, and every receipt says it is set.
func TestALeaseMaxEqualToTheLeaseIsSaidToBeSet(t *testing.T) {
	s := newScene(t)
	made := s.must(s.keeper, "create", verb.Args{"name": "quick", "lease": "5m", "lease_max": "5m"}).Render()
	has(t, made, "(its lease_max, set equal to the lease)")
	hasNot(t, made, "no lease_max")
	s.must(s.keeper, "add", verb.Args{"queue": "quick", "payload": "Hooli"})
	has(t, s.must(s.keeper, "read", verb.Args{"queue": "quick"}).Render(), "at most 5 minutes per take or extend (its lease_max, set equal to the lease)")
	has(t, s.must(s.keeper, "take", verb.Args{"queue": "quick", "lease": "3m", "request_id": "a"}).Render(),
		"lease: 3 minutes, as asked; at most 5 minutes (its lease_max, set equal to the lease)")
	over := s.do(s.keeper, "extend", verb.Args{"id": "1", "lease": "10m"})
	verbtest.Want(t, over, obs.BadRequest)
	has(t, over.Render(), "(its lease_max, set equal to the lease)")
}
