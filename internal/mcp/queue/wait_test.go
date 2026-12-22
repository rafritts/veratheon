package queue_test

import (
	"context"
	"database/sql"
	"strings"
	"testing"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/queue"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb/verbtest"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
)

// sleeps records each wait between runs and moves the clock on; then, if
// set, runs meanwhile once the clock has moved.
func (s *scene) sleeps(meanwhile func(k int)) *[]time.Duration {
	var got []time.Duration
	s.Sleep = func(ctx context.Context, d time.Duration) bool {
		if ctx.Err() != nil {
			return false
		}
		got = append(got, d)
		s.Clock.Advance(d)
		if meanwhile != nil {
			meanwhile(len(got))
		}
		return true
	}
	return &got
}

// takeRows is the queue op=take rows of the audit trail, once a write on
// machine A has carried what A buffered.
func (s *scene) takeRows() []store.LogEntry {
	s.T.Helper()
	s.must(s.keeper, "create", verb.Args{"name": "carry-" + strings.ReplaceAll(s.Clock.Now().Format("150405.000"), ".", "")})
	rows := verbtest.Read(s.World, func(ctx context.Context, conn *sql.Conn) ([]store.LogEntry, error) {
		return store.LogRows(ctx, conn, 500)
	})
	var out []store.LogEntry
	for _, r := range rows {
		if r.Verb == "queue" && r.Op == "take" {
			out = append(out, r)
		}
	}
	return out
}

func total(ds []time.Duration) time.Duration {
	var t time.Duration
	for _, d := range ds {
		t += d
	}
	return t
}

// Without wait=, a second vetter polled queue op=take for minutes. With
// wait= the take waits, at the door, and takes an item added meanwhile
// by a bot on another machine; the wait is one call in the audit trail,
// and a retry of its request_id hands the same item.
func TestAWaitingTakeTakesAnItemAddedMeanwhile(t *testing.T) {
	s := newScene(t)
	s.line()
	slept := s.sleeps(func(k int) {
		if k == 3 {
			s.Do(s.B, s.sales, queue.Verb, "add", verb.Args{"queue": "research", "payload": "Hooli"})
		}
	})
	took := s.must(s.scout, "take", verb.Args{"queue": "research", "wait": "50s", "request_id": "w1"})
	text := took.Render()
	has(t, text, "take from research after waiting 6s: 1 item is yours until", "Hooli")
	if len(*slept) != 3 || total(*slept) != 6*time.Second {
		t.Errorf("want three polls of 2s, got %v", *slept)
	}
	if rows := s.takeRows(); len(rows) != 1 || rows[0].Duration < 6*time.Second {
		t.Fatalf("a waiting take is one row in the audit trail, lasting the wait; got %d: %+v", len(rows), rows)
	}

	s.must(s.sales, "add", verb.Args{"queue": "research", "payload": "Initech"})
	*slept = nil
	again := s.must(s.scout, "take", verb.Args{"queue": "research", "wait": "50s", "request_id": "w1"})
	if again.Render() != text || len(*slept) != 0 {
		t.Fatalf("a retried request_id hands the same item at once:\n%s\n---\n%s", again.Render(), text)
	}
}

// A teammate's abandoned lease: the waiting take is run again just after
// the lease ends, as the empty answer knows it, not at the next poll.
func TestAWaitingTakePicksUpALapsedLeaseAsItEnds(t *testing.T) {
	s := newScene(t)
	s.line()
	s.must(s.sales, "add", verb.Args{"queue": "research", "payload": "Hooli"})
	s.must(s.scout, "take", verb.Args{"queue": "research", "lease": "1m", "request_id": "a"})
	s.Clock.Advance(29*time.Second + 300*time.Millisecond) // the lease ends in 30.7s
	start := s.Clock.Now()
	slept := s.sleeps(nil)
	took := s.must(s.writer, "take", verb.Args{"queue": "research", "wait": "50s", "request_id": "b"})
	has(t, took.Render(), "take from research after waiting 31s: 1 item is yours", "attempt 2 of 2", "Hooli")
	if got, want := s.Clock.Now().Sub(start), 30700*time.Millisecond+250*time.Millisecond; got != want {
		t.Errorf("taken %v into the wait, want %v: just after the lease end", got, want)
	}
	for _, d := range *slept {
		if d > verb.PollEvery {
			t.Errorf("a wait of %v between runs; at most %v", d, verb.PollEvery)
		}
	}
	if n := len(*slept); n != 16 {
		t.Errorf("want 15 polls and one short wake, got %d: %v", n, *slept)
	}
}

// Nothing comes: the wait runs out and the take answers as an empty take
// does, saying how long it waited, offering the same take again, writing
// one row and uploading nothing.
func TestAWaitingTakeThatFindsNothingSaysItWaited(t *testing.T) {
	s := newScene(t)
	s.line()
	slept := s.sleeps(nil)
	before := s.puts()
	empty := s.must(s.scout, "take", verb.Args{"queue": "research", "n": 3, "wait": "10s", "request_id": "w"}).Render()
	golden(t, "take_waited_empty", empty)
	has(t, empty, "take from research: nothing came in 10s of waiting. Nothing was taken, and nothing was written.",
		"supply: nothing has ever been added", "queue op=take queue=research n=3 wait=10s request_id=<new>")
	hasNot(t, empty, "with wait=50s")
	if total(*slept) != 10*time.Second || len(*slept) != 5 {
		t.Errorf("want five polls filling the 10s, got %v", *slept)
	}
	if s.puts() != before {
		t.Fatal("a wait that finds nothing uploads nothing")
	}
	if rows := s.takeRows(); len(rows) != 1 {
		t.Fatalf("a wait of five runs is one row in the audit trail, got %d", len(rows))
	}
}

// A take sent without wait answers at once, as before, and says how to
// wait: that is how bots learn of wait=.
func TestAnEmptyTakeWithoutWaitOffersIt(t *testing.T) {
	s := newScene(t)
	s.line()
	slept := s.sleeps(nil)
	empty := s.must(s.scout, "take", verb.Args{"queue": "research", "request_id": "a"}).Render()
	golden(t, "take_empty_offers_wait", empty)
	has(t, empty, "take from research: nothing is waiting. Nothing was taken",
		"with wait=50s a take waits up to 50s for an item, and takes a lapsed lease as it ends",
		"queue op=take queue=research wait=50s request_id=<new>")
	if len(*slept) != 0 {
		t.Fatal("a take without wait never waits")
	}
}

func TestAWaitAnswersAtOnceForADryRunARefusalOrAPausedQueue(t *testing.T) {
	s := newScene(t)
	s.line()
	slept := s.sleeps(nil)
	dry := s.must(s.scout, "take", verb.Args{"queue": "research", "wait": "50s", "dry_run": true})
	has(t, dry.Render(), "nothing is waiting")
	verbtest.Want(t, s.do(s.guest, "take", verb.Args{"queue": "research", "wait": "50s"}), obs.NoWriteGrant)
	s.must(s.keeper, "change", verb.Args{"queue": "research", "paused": true})
	verbtest.Want(t, s.do(s.scout, "take", verb.Args{"queue": "research", "wait": "50s"}), obs.QueuePaused)
	verbtest.Want(t, s.do(s.support, "take", verb.Args{"queue": "research", "wait": "50s", "why": "x"}), obs.NotForSupport)
	if len(*slept) != 0 {
		t.Fatalf("only an empty take waits; got %v", *slept)
	}
}

func TestWaitIsCappedAt50Seconds(t *testing.T) {
	s := newScene(t)
	s.line()
	s.sleeps(nil)
	for _, w := range []any{"51s", "1m", "-5s", "soon", float64(90)} {
		a := s.do(s.scout, "take", verb.Args{"queue": "research", "wait": w})
		verbtest.Want(t, a, obs.BadRequest)
		has(t, a.Render(), "argument wait must be a time such as 30s, at most 50s")
	}
	for _, w := range []any{"50s", "50", float64(20), "0"} {
		s.must(s.scout, "take", verb.Args{"queue": "research", "wait": w})
	}
}

// A caller that goes away ends the wait at once, with nothing taken.
func TestACallerLeavingEndsTheWait(t *testing.T) {
	s := newScene(t)
	s.line()
	ctx, cancel := context.WithCancel(context.Background())
	s.sleeps(func(k int) {
		if k == 2 {
			cancel()
			s.Do(s.B, s.sales, queue.Verb, "add", verb.Args{"queue": "research", "payload": "Hooli"})
		}
	})
	a := s.DoContext(ctx, s.A, s.scout, queue.Verb, "take", verb.Args{"queue": "research", "wait": "50s"})
	verbtest.Want(t, a, obs.Timeout)
	if st := s.state(1); st != "waiting" {
		t.Fatalf("an item added after the caller left must still wait, is %s", st)
	}
}

// The machine stopping ends the wait with one last ordinary run, which
// says the wait was cut short.
func TestShutdownEndsTheWaitWithTheEmptyAnswer(t *testing.T) {
	s := newScene(t)
	s.line()
	slept := s.sleeps(nil)
	s.Stopping = func() bool { return len(*slept) >= 2 }
	empty := s.must(s.scout, "take", verb.Args{"queue": "research", "wait": "50s"}).Render()
	has(t, empty, "nothing came in 4s of waiting, cut short because this server is restarting.")
	if rows := s.takeRows(); len(rows) != 1 {
		t.Fatalf("want one row, got %d", len(rows))
	}
}
