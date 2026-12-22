package queue_test

import (
	"context"
	"database/sql"
	"testing"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/issue"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb/verbtest"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
)

func (s *scene) item(id int64) store.QueueItem {
	s.T.Helper()
	return verbtest.Read(s.World, func(ctx context.Context, conn *sql.Conn) (store.QueueItem, error) {
		return store.QueueItemByID(ctx, conn, id)
	})
}

// A vetter sent pass= beside items= and was refused; a
// closer sent payload= beside pass= and it was not a known argument.
// Beside items=, pass= and payload= are every item's default; an item's
// own "pass" overrides it and "pass":null passes it nowhere.
func TestFinishTakesPassAndPayloadBesideItems(t *testing.T) {
	s := newScene(t)
	s.line()
	for _, c := range []string{"Hooli", "Initech", "Umbrella"} {
		s.must(s.sales, "add", verb.Args{"queue": "research", "payload": c})
	}
	took := s.must(s.scout, "take", verb.Args{"queue": "research", "n": 3, "request_id": "a"}).Render()
	// The template carries no pass of its own invention, and
	// one line says how to pass on.
	has(t, took, `queue op=finish items=[{"id":1,"result":"…"},{"id":2,"result":"…"},{"id":3,"result":"…"}] request_id=<new>`,
		`to pass on, add "pass":"<queue>" to an item in items=, or pass= beside items= for all: writing.`,
		`payload= beside pass= gives the new item its own; with no pass it is finished here.`)
	hasNot(t, took, `"pass":null`, `"pass":"writing"`)
	s.must(s.scout, "finish", verb.Args{"pass": "writing", "payload": "write it up", "items": []any{
		map[string]any{"id": 1, "result": "Hooli summarised"},
		map[string]any{"id": 2, "result": "Initech: nothing to write", "pass": nil},
		map[string]any{"id": 3, "result": "Umbrella summarised", "payload": "Umbrella, short"},
	}})
	if got := s.item(4); got.Queue != "writing" || got.ParentID != 1 || got.Payload != "write it up" {
		t.Fatalf("i4 = %+v", got)
	}
	if got := s.item(5); got.ParentID != 3 || got.Payload != "Umbrella, short" {
		t.Fatalf("i5 = %+v", got)
	}
	if s.state(2) != "done" {
		t.Fatalf("i2 is %s", s.state(2))
	}
	verbtest.Read(s.World, func(ctx context.Context, conn *sql.Conn) (int, error) {
		if _, err := store.QueueItemByID(ctx, conn, 6); err == nil {
			t.Fatal(`"pass":null passed i2 on`)
		}
		return 0, nil
	})

	// One item: payload= beside pass=.
	s.must(s.sales, "add", verb.Args{"queue": "research", "payload": "Soylent"})
	s.must(s.scout, "take", verb.Args{"queue": "research", "request_id": "b"})
	s.must(s.scout, "finish", verb.Args{"id": 6, "result": "Soylent summarised", "pass": "writing", "payload": "Soylent: two pages"})
	if got := s.item(7); got.ParentID != 6 || got.Payload != "Soylent: two pages" {
		t.Fatalf("i7 = %+v", got)
	}
}

// A failing bot with no Grant to read issues/ is told how many open
// issues concern its items, never their numbers, and offered no call on
// them.
func TestAFailHidesIssuesTheCallerMayNotRead(t *testing.T) {
	s := newScene(t)
	s.line()
	s.must(s.sales, "add", verb.Args{"queue": "research", "payload": "Hooli", "key": "lead-4"})
	verbtest.Want(t, s.Do(s.A, s.keeper, issue.Verb, "open", verb.Args{"title": "lead-4 has no phone"}), obs.OK)
	verbtest.Want(t, s.Do(s.A, s.keeper, s.lib, "revoke", verb.Args{"who": "@everyone", "level": "write", "on": "area issues"}), obs.OK)
	s.must(s.scout, "take", verb.Args{"queue": "research", "request_id": "a"})
	failed := s.must(s.scout, "fail", verb.Args{"id": 1, "reason": "no phone", "retry": false}).Render()
	has(t, failed, "issues: 1 open issue already concerns these items, in issues/, which no Grant lets you read")
	hasNot(t, failed, "#issues/1", "issue op=comment", "issue op=open")
}

// An add of many offered an undo for its first item only. The undo is
// one queue op=drop items=[…] for every item added, which the adder may
// send while nobody has taken them; all or none.
func TestAnAddOfManyIsUndoneInOneDrop(t *testing.T) {
	s := newScene(t)
	s.line()
	add := s.must(s.sales, "add", verb.Args{"queue": "research", "items": []any{
		map[string]any{"payload": "Hooli"}, map[string]any{"payload": "Initech"}, map[string]any{"payload": "Umbrella"},
	}}).Render()
	has(t, add, "undo:       queue op=drop items=[1, 2, 3] why=…")
	// One taken: the adder may not drop it, and nothing is dropped.
	s.must(s.scout, "take", verb.Args{"queue": "research", "request_id": "a"})
	verbtest.Want(t, s.do(s.sales, "drop", verb.Args{"items": []any{1, 2, 3}, "why": "added by mistake"}), obs.NoManageGrant)
	if s.state(2) != "waiting" {
		t.Fatalf("i2 is %s after a refused drop", s.state(2))
	}
	out := s.must(s.sales, "drop", verb.Args{"items": []any{"i2", 3}, "why": "added by mistake"}).Render()
	has(t, out, "queue drop  i2, i3", "you added it and nobody has taken it")
	if s.state(2) != "dropped" || s.state(3) != "dropped" {
		t.Fatalf("i2 %s, i3 %s", s.state(2), s.state(3))
	}
	// A manager drops any.
	s.must(s.keeper, "drop", verb.Args{"items": []any{1}, "why": "not needed"})
	if s.state(1) != "dropped" {
		t.Fatalf("a manager's drop left i1 %s", s.state(1))
	}
}
