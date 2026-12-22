package queue

import (
	"fmt"
	"strings"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
)

// A queue's lease is how long a take or extend holds an item when it asks
// for nothing else, and the most it may ask for unless the queue sets
// lease_max. Managers are held to it too: uncapped, a bot took for 24h on a
// queue whose lease was 30 minutes and sat on the work.

// spanArg is a whole span as lease= takes it: 90m, 2h.
func spanArg(d time.Duration) string {
	m := int(d / time.Minute)
	if m%60 == 0 {
		return fmt.Sprintf("%dh", m/60)
	}
	return fmt.Sprintf("%dm", m)
}

// capName says what the cap is: lease_max, or the lease itself. A
// lease_max equal to the lease is stored, so the receipt must not say no
// lease_max was set.
func capName(q store.Queue) string {
	switch {
	case q.LeaseMaxMinutes > q.LeaseMinutes:
		return "its lease_max"
	case q.LeaseMaxMinutes > 0:
		return "its lease_max, set equal to the lease"
	}
	return "its lease; no lease_max is set"
}

// overCap refuses a lease asked for beyond the queue's cap, with fix the
// same call at the cap; nil when within it.
func overCap(q store.Queue, asked time.Duration, op string, fix answer.Call) *answer.Refusal {
	if asked <= q.LeaseCap() {
		return nil
	}
	return &answer.Refusal{Code: obs.BadRequest, Fix: &fix,
		Why: fmt.Sprintf("lease=%s is over what one %s on %s may ask for: %s (%s). A manager raises it with queue op=change queue=%s lease_max=…. Nothing was changed.",
			spanArg(asked), op, q.Name, left(q.LeaseCap()), capName(q), q.Name)}
}

// leaseWithinMax refuses a lease_max below the lease; max 0 is none set.
func leaseWithinMax(lease, max int) error {
	if max != 0 && max < lease {
		return obs.Ef(obs.BadRequest, nil, "argument lease_max (%dm) must be at least the lease (%dm)", max, lease)
	}
	return nil
}

// leaseCheck is a receipt's account of the lease given: asked for, or the
// queue's, and the most one call may ask for.
func leaseCheck(q store.Queue, asked time.Duration) string {
	capped := q.LeaseMaxMinutes > q.LeaseMinutes
	which := "its lease; no lease_max set"
	if q.LeaseMaxMinutes > 0 {
		which = capName(q)
	}
	switch {
	case asked > 0:
		return fmt.Sprintf("%s, as asked; at most %s (%s)", left(asked), left(q.LeaseCap()), which)
	case capped:
		return fmt.Sprintf("%s, the queue's lease; lease= may ask for up to %s (its lease_max)", left(q.Lease()), left(q.LeaseCap()))
	}
	if q.LeaseMaxMinutes == 0 {
		which = "no lease_max set"
	}
	return fmt.Sprintf("%s, the queue's lease and the most one call may ask for (%s)", left(q.Lease()), which)
}

// shortLease is leaseCheck for a caller shown it whole and unchanged: the
// span, without what caps it.
func shortLease(check string) string {
	span, _, _ := strings.Cut(check, ",")
	return span
}
