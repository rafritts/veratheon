package queue_test

import (
	"testing"
	"time"

	"github.com/rafritts/veratheon/internal/mcp/enter"
	"github.com/rafritts/veratheon/internal/mcp/queue"
	"github.com/rafritts/veratheon/internal/mcp/verb"
	"github.com/rafritts/veratheon/internal/mcp/verb/verbtest"
	"github.com/rafritts/veratheon/internal/obs"
)

const (
	takeShort = "done means, how to pass on and the lease: unchanged since your take at"
	takeWhole = "done means (queue research):"
	passWhole = "payload= beside pass= gives the new item its own"
	readShort = "done means: unchanged since your read at"
	readDesc  = "done means:\n    One company. Done means a summary note under general/research/."
)

func (s *scene) briefing(t *testing.T) {
	t.Helper()
	verbtest.Want(t, s.Do(s.A, s.tyrant, enter.New(nil), "briefing", nil), obs.OK)
}

func (s *scene) feed(n int) {
	for range n {
		s.must(s.human, "add", verb.Args{"queue": "research", "payload": "a company"})
	}
}

// The first take shows repeating blocks whole; a later one only what is this
// take's, with one line naming the call that shows the rest.
func TestASecondTakeIsShortAndEnoughToAct(t *testing.T) {
	s := newScene(t)
	s.line()
	s.feed(3)
	first := s.must(s.tyrant, "take", verb.Args{"queue": "research", "request_id": "a"}).Render()
	has(t, first, takeWhole, "A finish is final", passWhole, "paused: no", "the queue's lease and the most one call may ask for", "a retry returns these same items")
	s.must(s.tyrant, "finish", verb.Args{"id": 1, "result": "ok"})
	s.Clock.Advance(3 * time.Minute)
	second := s.must(s.tyrant, "take", verb.Args{"queue": "research", "request_id": "b"}).Render()
	has(t, second, takeShort+" 09:00 UTC · queue op=read queue=research whole=true shows them",
		"i2 · attempt 1 of 2", "yours until 09:33:00 UTC", "pass=<queue> sends an item on: writing",
		"request_id: sent · lease: 30 minutes · stuck pile: 0 items",
		"undo:       queue op=release id=2", "queue op=finish id=2 result=… request_id=<new>", "queue op=extend id=2 note=…", "queue op=fail id=2 reason=…")
	hasNot(t, second, "Done means a summary note", "A finish is final", passWhole, "paused: no", "a retry returns these same items")
	if len(second) >= len(first) {
		t.Errorf("second take (%d bytes) is not shorter than the first (%d)", len(second), len(first))
	}
	// The pointer shows it whole.
	whole := s.must(s.tyrant, "read", verb.Args{"queue": "research", "whole": true}).Render()
	has(t, whole, "Done means a summary note", "A finish is final", "to pass on, add pass=<queue> to a finish", passWhole)
	// A take with no request_id is always warned.
	has(t, s.must(s.tyrant, "take", verb.Args{"queue": "research"}).Render(), takeShort, "request_id: none sent")
}

// A session starts at the briefing: the next take and read show it whole
// again. The briefing is a read and uploads nothing.
func TestABriefingShowsItAllWholeAgain(t *testing.T) {
	s := newScene(t)
	s.line()
	s.feed(4)
	has(t, s.must(s.tyrant, "take", verb.Args{"queue": "research", "request_id": "a"}).Render(), takeWhole)
	has(t, s.must(s.tyrant, "read", verb.Args{"queue": "research"}).Render(), "unchanged since your take")
	has(t, s.must(s.tyrant, "take", verb.Args{"queue": "research", "request_id": "b"}).Render(), takeShort)
	has(t, s.must(s.tyrant, "read", verb.Args{"queue": "research"}).Render(), readShort)

	puts := s.puts()
	s.briefing(t)
	if s.puts() != puts {
		t.Fatalf("the briefing uploaded the file")
	}
	read := s.must(s.tyrant, "read", verb.Args{"queue": "research"}).Render()
	has(t, read, readDesc)
	hasNot(t, read, readShort, "unchanged since your take")
	has(t, s.must(s.tyrant, "take", verb.Args{"queue": "research", "request_id": "c"}).Render(), takeWhole, passWhole)
	has(t, s.must(s.tyrant, "take", verb.Args{"queue": "research", "request_id": "d"}).Render(), takeShort)
	// The human's briefing changes nothing for tyrant.
	verbtest.Want(t, s.Do(s.A, s.human, enter.New(nil), "briefing", nil), obs.OK)
	has(t, s.must(s.tyrant, "read", verb.Args{"queue": "research"}).Render(), readShort)
}

// Whatever changed is shown whole: a new queue to pass to (take), and a
// changed description (read).
func TestAChangeShowsItWholeAgain(t *testing.T) {
	s := newScene(t)
	s.line()
	s.feed(4)
	s.must(s.tyrant, "take", verb.Args{"queue": "research", "request_id": "a"})
	s.must(s.tyrant, "read", verb.Args{"queue": "research"})
	has(t, s.must(s.tyrant, "take", verb.Args{"queue": "research", "request_id": "b"}).Render(), takeShort)

	s.must(s.human, "create", verb.Args{"name": "closing"})
	again := s.must(s.tyrant, "take", verb.Args{"queue": "research", "request_id": "c"}).Render()
	has(t, again, takeWhole, passWhole, "closing · writing")
	hasNot(t, again, "changed since your take")

	has(t, s.must(s.tyrant, "read", verb.Args{"queue": "research"}).Render(), readShort)
	s.Clock.Advance(time.Minute)
	s.must(s.human, "change", verb.Args{"queue": "research", "description": "Updated done means."})
	read := s.must(s.tyrant, "read", verb.Args{"queue": "research"}).Render()
	has(t, read, "Updated done means.")
	hasNot(t, read, readShort)
}

// Reads stay reads: remembering what a read showed uploads nothing.
func TestAShortenedReadWritesNothing(t *testing.T) {
	s := newScene(t)
	s.line()
	s.feed(1)
	puts := s.puts()
	has(t, s.must(s.tyrant, "read", verb.Args{"queue": "research"}).Render(), readDesc)
	has(t, s.must(s.tyrant, "read", verb.Args{"queue": "research"}).Render(), readShort)
	has(t, s.must(s.tyrant, "read", verb.Args{"queue": "research", "whole": true}).Render(), readDesc)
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
	has(t, s.must(s.tyrant, "take", verb.Args{"queue": "research", "dry_run": true}).Render(), takeWhole)
	has(t, s.must(s.tyrant, "take", verb.Args{"queue": "research", "request_id": "a"}).Render(), takeWhole, passWhole)
}

// Another machine, or this one after a restart, has no memory of the
// briefing or of reads: the take's record in the file decides, and a read
// is shown whole once more.
func TestAnotherMachineGoesByTheFile(t *testing.T) {
	s := newScene(t)
	s.line()
	s.feed(3)
	s.must(s.tyrant, "take", verb.Args{"queue": "research", "request_id": "a"})
	s.must(s.tyrant, "read", verb.Args{"queue": "research"})
	b := s.Do(s.B, s.tyrant, queue.Verb, "take", verb.Args{"queue": "research", "request_id": "b"})
	verbtest.Want(t, b, obs.OK)
	has(t, b.Render(), takeShort)
	r := s.Do(s.B, s.tyrant, queue.Verb, "read", verb.Args{"queue": "research"})
	has(t, r.Render(), "done means: unchanged since your take")
}
