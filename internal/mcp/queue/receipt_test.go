package queue_test

import (
	"strings"
	"testing"

	"github.com/rafritts/veratheon/internal/mcp/verb"
	"github.com/rafritts/veratheon/internal/mcp/verb/verbtest"
	"github.com/rafritts/veratheon/internal/obs"
)

// A batch finish receipt speaks for every item.
func TestAFinishReceiptSpeaksForEveryItem(t *testing.T) {
	s := newScene(t)
	s.line()
	for _, c := range []string{"Hooli", "Initech"} {
		s.must(s.human, "add", verb.Args{"queue": "research", "payload": c})
	}
	s.must(s.tyrant, "take", verb.Args{"queue": "research", "n": 2, "request_id": "a"})
	text := s.must(s.tyrant, "finish", verb.Args{"items": []any{
		map[string]any{"id": 1, "result": "Hooli: nothing to write"},
		map[string]any{"id": 2, "result": "Initech done", "pass": "writing"},
	}}).Render()
	has(t, text, "Rules on the next queue: writing:", "standing: you held it")
	for _, bad := range []string{"not run (nothing new was added)", "left"} {
		if strings.Contains(text, bad) {
			t.Errorf("the receipt says %q:\n%s", bad, text)
		}
	}
}

// A fail's undo line says what brings each item back: waiting goes to the
// next take, stuck is returned with queue op=requeue.
func TestAFailSaysWhatBringsTheItemBack(t *testing.T) {
	s := newScene(t)
	s.line()
	for _, c := range []string{"Hooli", "Initech", "Umbrella"} {
		s.must(s.human, "add", verb.Args{"queue": "research", "payload": c})
	}
	s.must(s.tyrant, "take", verb.Args{"queue": "research", "n": 3, "request_id": "a"})

	gaveUp := s.must(s.tyrant, "fail", verb.Args{"id": 1, "reason": "no such company", "retry": false}).Render()
	has(t, gaveUp, "a stuck item does not come back by itself: once the cause is fixed, return it with queue op=requeue id=1 why=…", "standing: you held it")
	if strings.Contains(gaveUp, "if it comes to you") {
		t.Errorf("a stuck item is said to come back by a take:\n%s", gaveUp)
	}

	// Several at once, all or none: one the caller does not hold stops
	// them all and leaves the others as they were.
	ref := s.do(s.tyrant, "fail", verb.Args{"items": []any{
		map[string]any{"id": 2, "reason": "site down"},
		map[string]any{"id": 1, "reason": "again"},
	}})
	verbtest.Want(t, ref, obs.Conflict)
	has(t, ref.Render(), "i1: ", "Nothing was given back")
	if st := s.state(2); st != "taken" {
		t.Fatalf("a refused batch failed i2: %s", st)
	}
	both := s.must(s.tyrant, "fail", verb.Args{"items": []any{
		map[string]any{"id": 2, "reason": "site down", "not_before": "2h"},
		map[string]any{"id": 3, "reason": "not a company", "retry": false},
	}}).Render()
	has(t, both, "queue fail  i2, i3  (waiting, stuck)", "i2 taken → waiting", "not before", "i3 taken → stuck",
		"goes to the next take from research", "queue op=requeue id=3")
	if s.state(2) != "waiting" || s.state(3) != "stuck" {
		t.Fatalf("i2 %s, i3 %s", s.state(2), s.state(3))
	}
	bad := s.do(s.tyrant, "fail", verb.Args{"items": []any{map[string]any{"id": 2}}})
	verbtest.Want(t, bad, obs.BadRequest)
	has(t, bad.Render(), "items item 1: reason")
}
