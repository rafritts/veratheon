package queue_test

import (
	"testing"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/enter"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/queue"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb/verbtest"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

const (
	takeShort  = "done means, how to pass on and the lease: unchanged since your take at"
	takeWhole  = "done means (queue research):"
	passWhole  = "payload= beside pass= gives the new item its own"
	readShort  = "done means, takers and adders: unchanged since your read at"
	readAccess = "takers: @keeper (custodian)"
)

func (s *scene) briefing(t *testing.T) {
	t.Helper()
	verbtest.Want(t, s.Do(s.A, s.scout, enter.New(nil, nil), "briefing", nil), obs.OK)
}

func (s *scene) feed(n int) {
	for range n {
		s.must(s.sales, "add", verb.Args{"queue": "research", "payload": "a company"})
	}
}

// Bots said a take repeated the same blocks on every call. The first take
// shows them whole; a later one only what is this take's, with one line
// naming the call that shows the rest, and still everything the next call
// needs: the items, the lease end, where pass= may send them, the finish,
// extend, fail and release calls.
func TestASecondTakeIsShortAndEnoughToAct(t *testing.T) {
	s := newScene(t)
	s.line()
	s.feed(3)
	first := s.must(s.scout, "take", verb.Args{"queue": "research", "request_id": "a"}).Render()
	has(t, first, takeWhole, "A finish is final for you", passWhole, "paused: no", "the queue's lease and the most one call may ask for", "a retry returns these same items")
	s.must(s.scout, "finish", verb.Args{"id": 1, "result": "ok"})
	s.Clock.Advance(3 * time.Minute)
	second := s.must(s.scout, "take", verb.Args{"queue": "research", "request_id": "b"}).Render()
	has(t, second, takeShort+" 09:00 UTC · queue op=read queue=research whole=true shows them",
		"i2 · attempt 1 of 2", "yours until 09:33:00 UTC", "pass=<queue> sends an item on: writing",
		"request_id: sent · lease: 30 minutes · stuck pile: 0 items",
		"undo:       queue op=release id=2", "queue op=finish id=2 result=… request_id=<new>", "queue op=extend id=2 note=…", "queue op=fail id=2 reason=…")
	hasNot(t, second, "Done means a summary note", "A finish is final", passWhole, "paused: no", "a retry returns these same items")
	if len(second) >= len(first) {
		t.Errorf("second take (%d bytes) is not shorter than the first (%d)", len(second), len(first))
	}
	// The pointer shows it whole.
	whole := s.must(s.scout, "read", verb.Args{"queue": "research", "whole": true}).Render()
	has(t, whole, "Done means a summary note", "A finish is final for you", "to pass on, add pass=<queue> to a finish", passWhole)
	// A take with no request_id is always warned.
	has(t, s.must(s.scout, "take", verb.Args{"queue": "research"}).Render(), takeShort, "request_id: none sent")
}

// A session starts at the briefing: a bot in a fresh context has forgotten
// the long form, so the next take and read show it whole again. The
// briefing is a read and uploads nothing.
func TestABriefingShowsItAllWholeAgain(t *testing.T) {
	s := newScene(t)
	s.line()
	s.feed(4)
	has(t, s.must(s.scout, "take", verb.Args{"queue": "research", "request_id": "a"}).Render(), takeWhole)
	has(t, s.must(s.scout, "read", verb.Args{"queue": "research"}).Render(), readAccess)
	has(t, s.must(s.scout, "take", verb.Args{"queue": "research", "request_id": "b"}).Render(), takeShort)
	has(t, s.must(s.scout, "read", verb.Args{"queue": "research"}).Render(), readShort)

	puts := s.puts()
	s.briefing(t)
	if s.puts() != puts {
		t.Fatalf("the briefing uploaded the file")
	}
	read := s.must(s.scout, "read", verb.Args{"queue": "research"}).Render()
	has(t, read, readAccess, "done means:\n    One company.")
	hasNot(t, read, readShort, "unchanged since your take")
	has(t, s.must(s.scout, "take", verb.Args{"queue": "research", "request_id": "c"}).Render(), takeWhole, passWhole)
	has(t, s.must(s.scout, "take", verb.Args{"queue": "research", "request_id": "d"}).Render(), takeShort)
	// Another bot's briefing changes nothing for this one.
	verbtest.Want(t, s.Do(s.A, s.writer, enter.New(nil, nil), "briefing", nil), obs.OK)
	has(t, s.must(s.scout, "read", verb.Args{"queue": "research"}).Render(), readShort)
}

// Whatever changed is shown whole: the description, a new queue to pass
// to (take), and the Grants on the queue (read).
func TestAChangeShowsItWholeAgain(t *testing.T) {
	s := newScene(t)
	s.line()
	s.feed(4)
	s.must(s.scout, "take", verb.Args{"queue": "research", "request_id": "a"})
	s.must(s.scout, "read", verb.Args{"queue": "research"})
	has(t, s.must(s.scout, "take", verb.Args{"queue": "research", "request_id": "b"}).Render(), takeShort)

	s.must(s.keeper, "create", verb.Args{"name": "closing"})
	again := s.must(s.scout, "take", verb.Args{"queue": "research", "request_id": "c"}).Render()
	has(t, again, takeWhole, passWhole, "closing · writing")
	hasNot(t, again, "changed since your take")

	has(t, s.must(s.scout, "read", verb.Args{"queue": "research"}).Render(), readShort)
	verbtest.Want(t, s.Do(s.A, s.keeper, s.lib, "grant", verb.Args{"who": "@vetters", "level": "read", "on": "queues/research/"}), obs.OK)
	read := s.must(s.scout, "read", verb.Args{"queue": "research"}).Render()
	has(t, read, "also see it: @vetters")
	hasNot(t, read, readShort)
}

// Reads stay reads: remembering what a read showed uploads nothing.
func TestAShortenedReadWritesNothing(t *testing.T) {
	s := newScene(t)
	s.line()
	s.feed(1)
	puts := s.puts()
	has(t, s.must(s.scout, "read", verb.Args{"queue": "research"}).Render(), readAccess)
	has(t, s.must(s.scout, "read", verb.Args{"queue": "research"}).Render(), readShort)
	has(t, s.must(s.scout, "read", verb.Args{"queue": "research", "whole": true}).Render(), readAccess)
	if s.puts() != puts {
		t.Fatalf("queue reads uploaded the file %d times", s.puts()-puts)
	}
}

// A dry run shows what a take would, and marks nothing as seen.
func TestADryRunTakeMarksNothingSeen(t *testing.T) {
	s := newScene(t)
	s.line()
	s.feed(2)
	s.briefing(t)
	has(t, s.must(s.scout, "take", verb.Args{"queue": "research", "dry_run": true}).Render(), takeWhole)
	has(t, s.must(s.scout, "take", verb.Args{"queue": "research", "request_id": "a"}).Render(), takeWhole, passWhole)
}

// Another machine, or this one after a restart, has no memory of the
// briefing or of reads: the take's record in the file decides, and a read
// is shown whole once more.
func TestAnotherMachineGoesByTheFile(t *testing.T) {
	s := newScene(t)
	s.line()
	s.feed(3)
	s.must(s.scout, "take", verb.Args{"queue": "research", "request_id": "a"})
	s.must(s.scout, "read", verb.Args{"queue": "research"})
	b := s.Do(s.B, s.scout, queue.Verb, "take", verb.Args{"queue": "research", "request_id": "b"})
	verbtest.Want(t, b, obs.OK)
	has(t, b.Render(), takeShort)
	r := s.Do(s.B, s.scout, queue.Verb, "read", verb.Args{"queue": "research"})
	has(t, r.Render(), readAccess)
}
