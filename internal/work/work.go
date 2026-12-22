// Package work is the state logic of queue items, apart from storage: how an
// item stands at a moment, what a lapse, a failure or a finish leaves it as,
// and who may still finish it. Leases lapse lazily: nothing sweeps, a read
// computes the state with Effective, and the next write on the queue
// records it. See VERATHEON_APP.md section 5, "Queues".
package work

import "time"

// The states an item is written in.
const (
	Waiting = "waiting"
	Taken   = "taken"
	Done    = "done"
	Stuck   = "stuck"
	Dropped = "dropped"
)

// Later is not a written state: a waiting item whose ready_at is still to
// come (not_before=, or a retry delay). Lists and counts show it apart.
const Later = "later"

// Item is what the state logic reads of an item.
type Item struct {
	State      string
	Attempts   int // takes so far
	TakenBy    string
	LeaseUntil time.Time
	ReadyAt    time.Time
}

// Lapsed says whether a taken item's lease has passed at now.
func Lapsed(it Item, now time.Time) bool {
	return it.State == Taken && !it.LeaseUntil.After(now)
}

// Effective is how the item stands at now, given the queue's attempts
// threshold: a lapsed item is waiting again, or stuck once it has been
// taken threshold times; a waiting item not yet ready is Later.
func Effective(it Item, now time.Time, threshold int) string {
	switch {
	case Lapsed(it, now):
		return AfterLapse(it.Attempts, threshold)
	case it.State == Waiting && it.ReadyAt.After(now):
		return Later
	}
	return it.State
}

// AfterLapse is the state a lapse leaves an item in.
func AfterLapse(attempts, threshold int) string {
	if attempts >= threshold {
		return Stuck
	}
	return Waiting
}

// AfterFail is the state a failure leaves an item in: back to waiting for
// another try, or stuck when the bot gives up or the threshold is reached.
// A failure never drops an item.
func AfterFail(attempts, threshold int, giveUp bool) string {
	if giveUp || attempts >= threshold {
		return Stuck
	}
	return Waiting
}

// Open says whether a state still needs work: waiting, taken or stuck.
// Only done and dropped items are ever pruned.
func Open(state string) bool { return state != Done && state != Dropped }

// Holding says whether who may still finish, extend or fail the item:
// it holds a live lease, or its lease lapsed and nobody has taken the item
// since (taken_by stays with the last taker until another take, a failure,
// a release or a requeue clears it). A finished or dropped item is held by
// nobody.
func Holding(it Item, who string) bool {
	return who != "" && it.TakenBy == who && Open(it.State)
}

// HeldByOther says whether someone other than who holds a live lease.
func HeldByOther(it Item, who string, now time.Time) bool {
	return it.State == Taken && it.TakenBy != who && !Lapsed(it, now)
}

// Takable says whether a take at now may hand the item out.
func Takable(it Item, now time.Time, threshold int) bool {
	return Effective(it, now, threshold) == Waiting
}
