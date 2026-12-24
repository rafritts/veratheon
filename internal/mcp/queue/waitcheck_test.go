package queue_test

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/rafritts/veratheon/internal/mcp/answer"
	"github.com/rafritts/veratheon/internal/mcp/queue"
	"github.com/rafritts/veratheon/internal/mcp/verb"
	"github.com/rafritts/veratheon/internal/mcp/verb/verbtest"
	"github.com/rafritts/veratheon/internal/obs"
	"github.com/rafritts/veratheon/internal/storage/memstore"
	"github.com/rafritts/veratheon/internal/workspace"
)

// cost is what the store and the lock were asked, counted from a mark.
type cost struct{ takes, gets, puts, heads int }

func (s *scene) cost() cost {
	return cost{takes: s.Lock.Takes(), gets: s.Store.Count(memstore.OpGet), puts: s.Store.Count(memstore.OpPut), heads: s.Store.Count(memstore.OpHead)}
}

// idle waits until neither machine runs a checkout, so a count starts
// with no runner holding the lock from an earlier write.
func (s *scene) idle() {
	s.T.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	for _, m := range []verbtest.Machine{s.A, s.B} {
		if err := m.Mgr.Idle(ctx, s.ID); err != nil {
			s.T.Fatal(err)
		}
	}
}

func (c cost) since(from cost) cost {
	return cost{c.takes - from.takes, c.gets - from.gets, c.puts - from.puts, c.heads - from.heads}
}

// Between the first run and the last a waiting take asks on the read path:
// one conditional Get per check, no lock and no upload.
func TestAWaitWithNothingTakeableTakesNoLockBetweenItsFirstAndLastRuns(t *testing.T) {
	s := sceneIn(verbtest.NewLocked(t))
	s.line()
	slept := s.sleeps(nil)

	s.idle()
	mark := s.cost()
	s.must(s.tyrant, "take", verb.Args{"queue": "research", "request_id": "once"})
	ordinary := s.cost().since(mark)
	s.idle()
	if ordinary.takes != 1 || ordinary.puts != 0 {
		t.Fatalf("an empty ordinary take: want one lock take and no upload, got %+v", ordinary)
	}

	mark = s.cost()
	s.must(s.tyrant, "take", verb.Args{"queue": "research", "wait": "10s", "request_id": "w"})
	got := s.cost().since(mark)
	checks := len(*slept) - 1 // the first run, then a check after each sleep but the last, then the last run
	if len(*slept) != 5 || checks != 4 {
		t.Fatalf("want five sleeps filling 10s, got %v", *slept)
	}
	want := cost{takes: 2 * ordinary.takes, gets: 2*ordinary.gets + checks, puts: 0, heads: 2 * ordinary.heads}
	t.Logf("an ordinary empty run costs %+v; a 10s wait with %d checks costs %+v", ordinary, checks, got)
	if got != want {
		t.Fatalf("a 10s wait: want the first and last runs' cost and one Get per check, %+v; got %+v (an ordinary run costs %+v)", want, got, ordinary)
	}
	if rows := s.takeRows(); len(rows) != 2 {
		t.Fatalf("the plain take and the wait are a row each, got %d", len(rows))
	}
}

// An item added on the other machine is noticed by a check and taken by
// the ordinary run that follows it, at once: the only write runs are the
// first and that one.
func TestAWaitingTakesCheckNoticesAnItemFromAnotherMachine(t *testing.T) {
	s := sceneIn(verbtest.NewLocked(t))
	s.line()
	var added cost
	s.idle()
	slept := s.sleeps(func(k int) {
		if k == 3 {
			m := s.cost()
			s.Do(s.B, s.human, queue.Verb, "add", verb.Args{"queue": "research", "payload": "Hooli"})
			s.idle() // B lets the lock go, so A's take is not refused it and asks again
			added = s.cost().since(m)
		}
	})
	mark := s.cost()
	took := s.must(s.tyrant, "take", verb.Args{"queue": "research", "wait": "50s", "request_id": "w"})
	has(t, took.Render(), "take from research after waiting 6s: 1 item is yours until", "Hooli")
	if len(*slept) != 3 {
		t.Errorf("want three sleeps, got %v", *slept)
	}
	if got := s.cost().since(mark).takes - added.takes; got != 2 {
		t.Errorf("want two lock takes of the waiting take's own (its first run and the take after the check), got %d", got)
	}
	if rows := s.takeRows(); len(rows) != 1 {
		t.Fatalf("a wait is one row, got %d", len(rows))
	}
}

// A lapsed lease is only noticed by the check (settling it is a write),
// just after it ends, and the ordinary run settles and takes it.
func TestAWaitingTakesCheckNoticesALapsedLeaseAsItEnds(t *testing.T) {
	s := sceneIn(verbtest.NewLocked(t))
	s.line()
	s.must(s.human, "add", verb.Args{"queue": "research", "payload": "Hooli"})
	s.must(s.tyrant, "take", verb.Args{"queue": "research", "lease": "1m", "request_id": "a"})
	s.Clock.Advance(53 * time.Second) // the lease ends in 7s
	start := s.Clock.Now()
	s.sleeps(nil)
	s.idle()
	mark := s.cost()
	took := s.must(s.human, "take", verb.Args{"queue": "research", "wait": "50s", "request_id": "b"})
	has(t, took.Render(), "take from research after waiting 8s: 1 item is yours", "attempt 2 of 2", "lapsed leases settled first: 1 item")
	if got, want := s.Clock.Now().Sub(start), 7250*time.Millisecond; got != want {
		t.Errorf("taken %v into the wait, want %v: just after the lease end", got, want)
	}
	if got := s.cost().since(mark); got.takes != 2 || got.puts != 1 {
		t.Errorf("want two write runs (first, and the take) and one upload, got %+v", got)
	}
}

// Queue removed mid-wait: the check is refused, writes nothing, and the
// ordinary run that follows gives the ordinary refusal, logged once.
func TestQueueRemovedMidWaitGivesTheOrdinaryRefusal(t *testing.T) {
	s := newScene(t)
	s.must(s.human, "create", verb.Args{"name": "vetting"})
	slept := s.sleeps(func(k int) {
		if k == 2 {
			verbtest.Want(s.T, s.Do(s.B, s.human, queue.Verb, "change", verb.Args{"queue": "vetting", "remove": true}), obs.OK)
		}
	})
	verbtest.Want(t, s.do(s.tyrant, "take", verb.Args{"queue": "vetting", "wait": "50s", "request_id": "w"}), obs.NotFound)
	if len(*slept) != 2 {
		t.Errorf("the first check after the removal ends the wait; slept %v", *slept)
	}
	if rows := s.takeRows(); len(rows) != 1 {
		t.Fatalf("want one take row, got %d: %+v", len(rows), rows)
	}
}

// Two waiters, one item: both checks see it, one take gets it, and the
// other comes back empty and goes on waiting until its wait runs out.
func TestTwoWaitersOneItem(t *testing.T) {
	s := sceneIn(verbtest.NewLocked(t))
	s.line()
	type bed struct {
		asleep chan time.Duration
		wake   chan struct{}
	}
	type who struct{}
	beds := map[string]*bed{}
	for _, n := range []string{"tyrant", "human"} {
		beds[n] = &bed{asleep: make(chan time.Duration), wake: make(chan struct{})}
	}
	s.Sleep = func(ctx context.Context, d time.Duration) bool {
		b := beds[ctx.Value(who{}).(string)]
		b.asleep <- d
		<-b.wake
		return ctx.Err() == nil
	}
	wait := func(name string, m verbtest.Machine, cred workspace.Credential) chan answer.Answer {
		done := make(chan answer.Answer, 1)
		ctx := context.WithValue(context.Background(), who{}, name)
		go func() {
			done <- s.DoContext(ctx, m, cred, queue.Verb, "take", verb.Args{"queue": "research", "wait": "10s", "request_id": name})
		}()
		return done
	}
	tyrantDone := wait("tyrant", s.A, s.tyrant)
	<-beds["tyrant"].asleep
	humanDone := wait("human", s.B, s.human)
	<-beds["human"].asleep

	s.Do(s.B, s.human, queue.Verb, "add", verb.Args{"queue": "research", "payload": "Hooli"})
	var once sync.Once
	s.Store.OnCall(func(c memstore.Call) {
		if c.Op != memstore.OpPut || c.After {
			return
		}
		once.Do(func() {
			before := s.Lock.Takes()
			beds["human"].wake <- struct{}{}
			for deadline := time.Now().Add(10 * time.Second); s.Lock.Takes() == before; {
				if time.Now().After(deadline) {
					t.Error("human never went for the lock after its check")
					return
				}
				time.Sleep(time.Millisecond)
			}
		})
	})
	s.Clock.Advance(2 * time.Second)
	beds["tyrant"].wake <- struct{}{}
	took := <-tyrantDone
	verbtest.Want(t, took, obs.OK)
	has(t, took.Render(), "take from research after waiting 2s: 1 item is yours", "Hooli")
	s.Store.OnCall(nil)

	var empty answer.Answer
	for empty.Body == "" && empty.Refusal == nil {
		select {
		case d := <-beds["human"].asleep:
			s.Clock.Advance(d)
			beds["human"].wake <- struct{}{}
		case empty = <-humanDone:
		}
	}
	verbtest.Want(t, empty, obs.OK)
	has(t, empty.Render(), "take from research: nothing came in 10s of waiting.")
	// Human's row is buffered on B: a write there carries it.
	verbtest.Want(t, s.Do(s.B, s.human, queue.Verb, "create", verb.Args{"name": "carry-b"}), obs.OK)
	if rows := s.takeRows(); len(rows) != 2 {
		t.Fatalf("two waits, two rows; got %d", len(rows))
	}
}
