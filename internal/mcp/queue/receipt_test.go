package queue_test

import (
	"strings"
	"testing"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb/verbtest"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

// Receipts said things that were not so. A batch finish
// whose first item passed nothing on said the Rules on the next queue were
// "not run (nothing new was added)", though a later item added one; a
// finish said "you hold it, 4 minutes left" of an item it had just
// finished.
func TestAFinishReceiptSpeaksForEveryItem(t *testing.T) {
	s := newScene(t)
	s.line()
	for _, c := range []string{"Hooli", "Initech"} {
		s.must(s.sales, "add", verb.Args{"queue": "research", "payload": c})
	}
	s.must(s.scout, "take", verb.Args{"queue": "research", "n": 2, "request_id": "a"})
	text := s.must(s.scout, "finish", verb.Args{"items": []any{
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

// A give-up's undo line said "take it again from the queue
// if it comes to you", but a stuck item never comes to anyone: only a
// manager's requeue returns it.
func TestAFailSaysWhatBringsTheItemBack(t *testing.T) {
	s := newScene(t)
	s.line()
	for _, c := range []string{"Hooli", "Initech", "Umbrella"} {
		s.must(s.sales, "add", verb.Args{"queue": "research", "payload": c})
	}
	s.must(s.scout, "take", verb.Args{"queue": "research", "n": 3, "request_id": "a"})

	gaveUp := s.must(s.scout, "fail", verb.Args{"id": 1, "reason": "no such company", "retry": false}).Render()
	// Bots asked how a stuck item comes back once the cause is fixed: the
	// line names who manages the queue.
	has(t, gaveUp, "only a manager returns it, once the cause is fixed, with queue op=requeue id=1 why=… (manage on queues/research/: @keeper (custodian), the librarian and the Chief of Staff)", "standing: you held it")
	if strings.Contains(gaveUp, "if it comes to you") {
		t.Errorf("a stuck item is said to come back by a take:\n%s", gaveUp)
	}

	// Several at once, all or none: one the caller does not hold stops
	// them all and leaves the others as they were.
	ref := s.do(s.scout, "fail", verb.Args{"items": []any{
		map[string]any{"id": 2, "reason": "site down"},
		map[string]any{"id": 1, "reason": "again"},
	}})
	verbtest.Want(t, ref, obs.Conflict)
	has(t, ref.Render(), "i1: ", "Nothing was given back")
	if st := s.state(2); st != "taken" {
		t.Fatalf("a refused batch failed i2: %s", st)
	}
	both := s.must(s.scout, "fail", verb.Args{"items": []any{
		map[string]any{"id": 2, "reason": "site down", "not_before": "2h"},
		map[string]any{"id": 3, "reason": "not a company", "retry": false},
	}}).Render()
	has(t, both, "queue fail  i2, i3  (waiting, stuck)", "i2 taken → waiting", "not before", "i3 taken → stuck",
		"goes to the next bot that takes from research, which may be you", "queue op=requeue id=3")
	if s.state(2) != "waiting" || s.state(3) != "stuck" {
		t.Fatalf("i2 %s, i3 %s", s.state(2), s.state(3))
	}
	bad := s.do(s.scout, "fail", verb.Args{"items": []any{map[string]any{"id": 2}}})
	verbtest.Want(t, bad, obs.BadRequest)
	has(t, bad.Render(), "items item 1: reason")
}

// The Chief of Staff's queue op=list said "you may
// take from 2", and it read itself as a taker. It may, by its rank, as an
// override; the header first names who takes by Grant, then says so.
func TestTheChiefOfStaffListSaysItsTakesAreOverrides(t *testing.T) {
	s := newScene(t)
	s.line()
	s.must(s.keeper, "create", verb.Args{"name": "vetting", "takers": []any{"@vetters"}})
	text := s.must(s.cos, "list", nil).Render()
	has(t, text, "queues (3) · takers by Grant: vetting @vetters · you may take from these too, by your rank, as an override, outside those takers · and from 2 as a named taker",
		"you manage by your rank, as an override")
	if strings.Contains(s.must(s.vetter, "list", nil).Render(), "override") {
		t.Error("a bot taking by Grant is told of an override")
	}
}
