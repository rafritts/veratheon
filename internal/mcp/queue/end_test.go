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

func (s *scene) queueRow(name string) store.Queue {
	s.T.Helper()
	return verbtest.Read(s.World, func(ctx context.Context, conn *sql.Conn) (store.Queue, error) {
		return store.QueueByName(ctx, conn, name)
	})
}

// endedBy is who stands behind "that is all for now" on a queue, "" for
// nobody.
func (s *scene) endedBy(name string) string {
	s.T.Helper()
	q := s.queueRow(name)
	if q.EndedAt.IsZero() != (q.EndedBy == "") {
		s.T.Fatalf("queue %s ended_at %v but ended_by %q", name, q.EndedAt, q.EndedBy)
	}
	return q.EndedBy
}

// A vetter that emptied its queue could not tell a feeder still working
// from one that had finished, and waited minutes. The feeder says that is
// all for now; a waiting take on the empty queue then answers at once,
// naming who said it and when, and what is held elsewhere.
func TestThatIsAllForNowEndsAWaitAtOnce(t *testing.T) {
	s := newScene(t)
	s.line()
	s.must(s.sales, "add", verb.Args{"queue": "research", "payload": "Hooli"})
	s.must(s.scout, "take", verb.Args{"queue": "research", "request_id": "t1"})
	said := s.must(s.sales, "end", verb.Args{"queue": "research"}).Render()
	has(t, said, "did:        queue end  research", "a take that finds research empty answers at once",
		"undo:       queue op=end queue=research withdraw=true", "may add: read on queues/research/ lets you add")
	if got := s.endedBy("research"); got != "p_sales-bot" {
		t.Fatalf("ended_by = %q", got)
	}

	slept := s.sleeps(nil)
	start := s.Clock.Now()
	before := s.puts()
	empty := s.must(s.writer, "take", verb.Args{"queue": "research", "wait": "50s", "request_id": "w1"}).Render()
	if len(*slept) != 0 || s.Clock.Now() != start {
		t.Fatalf("a take on an empty queue said to be done waited %v", *slept)
	}
	has(t, empty, "take from research: nothing is waiting, and @sales-bot said that is all for now just now.",
		"1 taken by others", "done for now: there is no need to wait", "next:   queue op=list")
	hasNot(t, empty, "wait=50s", "waiting is reasonable")
	if s.puts() != before {
		t.Fatal("an empty take uploads nothing")
	}
	if s.state(1) != "taken" {
		t.Fatalf("i1 is %s", s.state(1))
	}

	// Read and list show it where they show the queue's state.
	has(t, s.must(s.writer, "read", verb.Args{"queue": "research"}).Render(), "that is all for now, said by @sales-bot just now")
	has(t, s.must(s.writer, "list", verb.Args{}).Render(), "that is all for now (@sales-bot)")

	// Without it, the empty take says nobody has said so.
	plain := s.must(s.writer, "take", verb.Args{"queue": "writing", "request_id": "w2"}).Render()
	has(t, plain, "nobody has said that is all for now (queue op=end), so waiting is reasonable")
}

// A take already waiting when the feeder says so wakes at the next check
// and answers, rather than waiting out its 50 seconds.
func TestThatIsAllForNowWakesAWaitingTake(t *testing.T) {
	s := newScene(t)
	s.line()
	slept := s.sleeps(func(k int) {
		if k == 2 {
			s.Do(s.B, s.sales, queue.Verb, "end", verb.Args{"queue": "research"})
		}
	})
	start := s.Clock.Now()
	text := s.must(s.scout, "take", verb.Args{"queue": "research", "wait": "50s", "request_id": "w"}).Render()
	has(t, text, "take from research: nothing came in 4s of waiting, and @sales-bot said that is all for now")
	if got := s.Clock.Now().Sub(start); got != 2*verb.PollEvery || len(*slept) != 2 {
		t.Fatalf("answered %v into the wait after %v; want two polls", got, *slept)
	}
}

// Only a bot that may add says it: a bot the adders Rule leaves out is
// refused and nothing is stored; a taker and a manager may.
func TestThatIsAllForNowIsForAdders(t *testing.T) {
	s := newScene(t)
	s.must(s.keeper, "create", verb.Args{"name": "vetting", "takers": []any{"@vetters"}, "adders": []any{"@sweepers"}})
	ref := s.do(s.writer, "end", verb.Args{"queue": "vetting"})
	verbtest.Want(t, ref, obs.NotAnAdder)
	has(t, ref.Render(), "Only a bot that may add says that is all; nothing was changed.")
	hasNot(t, ref.Render(), "Nothing was added")
	if s.endedBy("vetting") != "" {
		t.Fatal("a refused end was stored")
	}
	verbtest.Want(t, s.do(s.guest, "end", verb.Args{"queue": "vetting"}), obs.NoReadGrant)
	s.must(s.vetter, "end", verb.Args{"queue": "vetting"})
	again := s.must(s.keeper, "end", verb.Args{"queue": "vetting"}).Render()
	has(t, again, "@vetter already said that is all for now on queue vetting just now; nothing was changed")
	if s.endedBy("vetting") != "p_vetter" {
		t.Fatal("saying it again changed who said it")
	}
}

// It is not a lock: the next add, by anyone, takes it back, and so does
// an item passed back in by a later stage.
func TestAnAddOrAPassBackTakesItBack(t *testing.T) {
	s := newScene(t)
	s.line()
	s.must(s.sales, "end", verb.Args{"queue": "research"})
	added := s.must(s.writer, "add", verb.Args{"queue": "research", "payload": "Hooli"}).Render()
	has(t, added, "next:       queue op=list · queue op=end queue=research")
	hasNot(t, added, "that is all")
	if s.endedBy("research") != "" {
		t.Fatal("an add left that is all for now standing")
	}

	s.must(s.scout, "take", verb.Args{"queue": "research", "request_id": "t1"})
	s.must(s.scout, "finish", verb.Args{"id": 1, "result": "done", "pass": "writing"})
	s.must(s.sales, "end", verb.Args{"queue": "research"})
	s.must(s.writer, "take", verb.Args{"queue": "writing", "request_id": "t2"})
	s.must(s.writer, "finish", verb.Args{"id": 2, "result": "thin", "pass": "research"})
	if s.endedBy("research") != "" {
		t.Fatal("an item sent back left that is all for now standing")
	}
	took := s.must(s.scout, "take", verb.Args{"queue": "research", "request_id": "t3"}).Render()
	has(t, took, "1 item is yours")
}

// It is recorded as a queue change, a retry of its request_id answers
// from the log without saying it again, and withdraw=true takes it back,
// with the way back to it as its undo.
func TestThatIsAllForNowIsRecordedReplayedAndWithdrawn(t *testing.T) {
	s := newScene(t)
	s.line()
	first := s.must(s.sales, "end", verb.Args{"queue": "research", "request_id": "e1"}).Render()
	s.must(s.writer, "add", verb.Args{"queue": "research", "payload": "Hooli"})
	again := s.must(s.sales, "end", verb.Args{"queue": "research", "request_id": "e1"}).Render()
	if again != first {
		t.Fatalf("a retried request_id answers as the first time:\n%s\n---\n%s", again, first)
	}
	if s.endedBy("research") != "" {
		t.Fatal("a replay said it again")
	}

	s.must(s.sales, "end", verb.Args{"queue": "research"})
	s.Clock.Advance(3 * time.Minute)
	back := s.must(s.vetter, "end", verb.Args{"queue": "research", "withdraw": true}).Render()
	has(t, back, "queue end  research  (withdrawn)", "said by @sales-bot 3 minutes ago, taken back", "undo:       queue op=end queue=research")
	if s.endedBy("research") != "" {
		t.Fatal("withdraw left it standing")
	}
	has(t, s.must(s.vetter, "end", verb.Args{"queue": "research", "withdraw": true}).Render(), "Nobody has said that is all for now on queue research; nothing was changed")

	changes := verbtest.Read(s.World, func(ctx context.Context, conn *sql.Conn) ([]store.StructureChange, error) {
		cs, _, err := store.StructureChangesSince(ctx, conn, time.Time{}, time.Time{}, 100)
		return cs, err
	})
	var said, taken int
	for _, c := range changes {
		if c.Kind != store.StructQueue || c.Target != "queues/research/" {
			continue
		}
		switch {
		case strings.HasSuffix(c.After, "that is all for now") && !strings.HasSuffix(c.Before, "that is all for now"):
			said++
		case strings.HasSuffix(c.Before, "that is all for now") && !strings.HasSuffix(c.After, "that is all for now"):
			taken++
		}
	}
	if said != 2 || taken != 2 {
		t.Fatalf("want two said and two taken back (by an add, by withdraw) recorded, got %d and %d", said, taken)
	}
}
