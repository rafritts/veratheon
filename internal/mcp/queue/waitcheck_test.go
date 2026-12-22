package queue_test

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/queue"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb/verbtest"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/storage/memstore"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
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

// The reviewer's find: each poll of a waiting take was a full write
// checkout, the lock taken and let go and the whole file copied to a
// working copy. Between the first run and the last a waiting take now
// asks on the read path: one conditional Get per check, no lock (so no
// checkout group and no working copy, which only a group makes) and no
// upload.
func TestAWaitWithNothingTakeableTakesNoLockBetweenItsFirstAndLastRuns(t *testing.T) {
	s := sceneIn(verbtest.NewLocked(t))
	s.line()
	slept := s.sleeps(nil)

	s.idle()
	mark := s.cost()
	s.must(s.scout, "take", verb.Args{"queue": "research", "request_id": "once"})
	ordinary := s.cost().since(mark)
	s.idle()
	if ordinary.takes != 1 || ordinary.puts != 0 {
		t.Fatalf("an empty ordinary take: want one lock take and no upload, got %+v", ordinary)
	}

	mark = s.cost()
	s.must(s.scout, "take", verb.Args{"queue": "research", "wait": "10s", "request_id": "w"})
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
			s.Do(s.B, s.sales, queue.Verb, "add", verb.Args{"queue": "research", "payload": "Hooli"})
			s.idle() // B lets the lock go, so A's take is not refused it and asks again
			added = s.cost().since(m)
		}
	})
	mark := s.cost()
	took := s.must(s.scout, "take", verb.Args{"queue": "research", "wait": "50s", "request_id": "w"})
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
	s.must(s.sales, "add", verb.Args{"queue": "research", "payload": "Hooli"})
	s.must(s.scout, "take", verb.Args{"queue": "research", "lease": "1m", "request_id": "a"})
	s.Clock.Advance(53 * time.Second) // the lease ends in 7s
	start := s.Clock.Now()
	s.sleeps(nil)
	s.idle()
	mark := s.cost()
	took := s.must(s.writer, "take", verb.Args{"queue": "research", "wait": "50s", "request_id": "b"})
	has(t, took.Render(), "take from research after waiting 8s: 1 item is yours", "attempt 2 of 2", "lapsed leases settled first: 1 item")
	if got, want := s.Clock.Now().Sub(start), 7250*time.Millisecond; got != want {
		t.Errorf("taken %v into the wait, want %v: just after the lease end", got, want)
	}
	if got := s.cost().since(mark); got.takes != 2 || got.puts != 1 {
		t.Errorf("want two write runs (first, and the take) and one upload, got %+v", got)
	}
}

// Access removed mid-wait: the check is refused, writes nothing, and the
// ordinary run that follows gives the ordinary refusal, logged once.
func TestAccessRemovedMidWaitGivesTheOrdinaryRefusal(t *testing.T) {
	for _, c := range []struct {
		name   string
		remove func(s *scene)
		code   obs.Code
	}{
		{"Grant revoked", func(s *scene) {
			verbtest.Want(s.T, s.Do(s.B, s.keeper, s.lib, "revoke", verb.Args{"who": "@vetters", "level": "write", "on": "queues/vetting/"}), obs.OK)
		}, obs.NoWriteGrant},
		{"bot evicted", func(s *scene) {
			verbtest.Want(s.T, s.Do(s.B, s.keeper, s.lib, "evict", verb.Args{"who": "@vetter"}), obs.OK)
		}, obs.Evicted},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := newScene(t)
			s.must(s.keeper, "create", verb.Args{"name": "vetting", "takers": []any{"@vetters"}})
			slept := s.sleeps(func(k int) {
				if k == 2 {
					c.remove(s)
				}
			})
			verbtest.Want(t, s.do(s.vetter, "take", verb.Args{"queue": "vetting", "wait": "50s", "request_id": "w"}), c.code)
			if len(*slept) != 2 {
				t.Errorf("the first check after the removal ends the wait; slept %v", *slept)
			}
			// The refused take is logged; the refused check leaves no row,
			// so the wait is the one row of the ordinary refusal.
			if rows := s.takeRows(); len(rows) != 1 {
				t.Fatalf("want one take row, got %d: %+v", len(rows), rows)
			}
		})
	}
}

// Two waiters, one item: both checks see it, one take gets it, and the
// other comes back empty and goes on waiting until its wait runs out.
// The scout's upload is held until the writer, on the other machine, has
// checked and gone for the lock, so both have seen the item.
func TestTwoWaitersOneItem(t *testing.T) {
	s := sceneIn(verbtest.NewLocked(t))
	s.line()
	type bed struct {
		asleep chan time.Duration
		wake   chan struct{}
	}
	type who struct{}
	beds := map[string]*bed{}
	for _, n := range []string{"scout", "writer"} {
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
	scoutDone := wait("scout", s.A, s.scout)
	<-beds["scout"].asleep
	writerDone := wait("writer", s.B, s.writer)
	<-beds["writer"].asleep

	s.Do(s.B, s.sales, queue.Verb, "add", verb.Args{"queue": "research", "payload": "Hooli"})
	var once sync.Once
	s.Store.OnCall(func(c memstore.Call) {
		if c.Op != memstore.OpPut || c.After {
			return
		}
		once.Do(func() {
			before := s.Lock.Takes()
			beds["writer"].wake <- struct{}{}
			for deadline := time.Now().Add(10 * time.Second); s.Lock.Takes() == before; {
				if time.Now().After(deadline) {
					t.Error("the writer never went for the lock after its check")
					return
				}
				time.Sleep(time.Millisecond)
			}
		})
	})
	s.Clock.Advance(2 * time.Second)
	beds["scout"].wake <- struct{}{}
	took := <-scoutDone
	verbtest.Want(t, took, obs.OK)
	has(t, took.Render(), "take from research after waiting 2s: 1 item is yours", "Hooli")
	s.Store.OnCall(nil)

	var empty answer.Answer
	for empty.Body == "" && empty.Refusal == nil {
		select {
		case d := <-beds["writer"].asleep:
			s.Clock.Advance(d)
			beds["writer"].wake <- struct{}{}
		case empty = <-writerDone:
		}
	}
	verbtest.Want(t, empty, obs.OK)
	has(t, empty.Render(), "take from research: nothing came in 10s of waiting.")
	// The writer's row is buffered on B: a write there carries it.
	verbtest.Want(t, s.Do(s.B, s.keeper, queue.Verb, "create", verb.Args{"name": "carry-b"}), obs.OK)
	if rows := s.takeRows(); len(rows) != 2 {
		t.Fatalf("two waits, two rows; got %d", len(rows))
	}
}
