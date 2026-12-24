package queue_test

import (
	"context"
	"database/sql"
	"testing"

	"github.com/rafritts/veratheon/internal/mcp/verb"
	"github.com/rafritts/veratheon/internal/mcp/verb/verbtest"
	"github.com/rafritts/veratheon/internal/store"
)

func (s *scene) item(id int64) store.QueueItem {
	s.T.Helper()
	return verbtest.Read(s.World, func(ctx context.Context, conn *sql.Conn) (store.QueueItem, error) {
		return store.QueueItemByID(ctx, conn, id)
	})
}

// Beside items=, pass= and payload= are every item's default; an item's
// own "pass" overrides it and "pass":null passes it nowhere.
func TestFinishTakesPassAndPayloadBesideItems(t *testing.T) {
	s := newScene(t)
	s.line()
	for _, c := range []string{"Hooli", "Initech", "Umbrella"} {
		s.must(s.human, "add", verb.Args{"queue": "research", "payload": c})
	}
	took := s.must(s.tyrant, "take", verb.Args{"queue": "research", "n": 3, "request_id": "a"}).Render()
	has(t, took, `queue op=finish items=[{"id":1,"result":"…"},{"id":2,"result":"…"},{"id":3,"result":"…"}] request_id=<new>`,
		`to pass on, add "pass":"<queue>" to an item in items=, or pass= beside items= for all: writing.`,
		`payload= beside pass= gives the new item its own; with no pass it is finished here.`)
	hasNot(t, took, `"pass":null`, `"pass":"writing"`)
	s.must(s.tyrant, "finish", verb.Args{"pass": "writing", "payload": "write it up", "items": []any{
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
	s.must(s.human, "add", verb.Args{"queue": "research", "payload": "Soylent"})
	s.must(s.tyrant, "take", verb.Args{"queue": "research", "request_id": "b"})
	s.must(s.tyrant, "finish", verb.Args{"id": 6, "result": "Soylent summarised", "pass": "writing", "payload": "Soylent: two pages"})
	if got := s.item(7); got.ParentID != 6 || got.Payload != "Soylent: two pages" {
		t.Fatalf("i7 = %+v", got)
	}
}

// An add of many has one queue op=drop items=[…] undo for every item added.
func TestAnAddOfManyIsUndoneInOneDrop(t *testing.T) {
	s := newScene(t)
	s.line()
	add := s.must(s.human, "add", verb.Args{"queue": "research", "items": []any{
		map[string]any{"payload": "Hooli"}, map[string]any{"payload": "Initech"}, map[string]any{"payload": "Umbrella"},
	}}).Render()
	has(t, add, "undo:       queue op=drop items=[1, 2, 3] why=…")
	out := s.must(s.human, "drop", verb.Args{"items": []any{"i2", 3}, "why": "added by mistake"}).Render()
	has(t, out, "queue drop  i2, i3")
	if s.state(2) != "dropped" || s.state(3) != "dropped" {
		t.Fatalf("i2 %s, i3 %s", s.state(2), s.state(3))
	}
	s.must(s.tyrant, "drop", verb.Args{"items": []any{1}, "why": "not needed"})
	if s.state(1) != "dropped" {
		t.Fatalf("drop left i1 %s", s.state(1))
	}
}
