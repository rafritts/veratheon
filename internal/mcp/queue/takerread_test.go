package queue_test

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/queue"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb/verbtest"
	"github.com/rafritts/veratheon-tyrant/internal/store"
)

// retry=false read "you gave up" when the workspace's own
// process said to set such items aside, and "attempts: 1 of 2 used" made a
// bot wonder whether the item would come back. The receipt says it was set
// aside, shows no attempts, and says what brings it back.
func TestASetAsideReadsAsAChoiceAndCountsNoAttempts(t *testing.T) {
	s := newScene(t)
	s.line()
	s.must(s.sales, "add", verb.Args{"queue": "research", "payload": "Hooli"})
	s.must(s.sales, "add", verb.Args{"queue": "research", "payload": "Initech"})
	s.must(s.scout, "take", verb.Args{"queue": "research", "n": 2, "request_id": "a"})
	aside := s.must(s.scout, "fail", verb.Args{"id": 1, "reason": "data missing", "retry": false}).Render()
	has(t, aside, "i1 taken → stuck (you set it aside: retry=false)",
		"a stuck item does not come back by itself: only a manager returns it, once the cause is fixed, with queue op=requeue id=1")
	hasNot(t, aside, "gave up", "attempts:")
	// A retry still counts its attempts.
	has(t, s.must(s.scout, "fail", verb.Args{"id": 2, "reason": "site down"}).Render(), "attempts: 1 of 2 used")
	read := s.must(s.keeper, "read", verb.Args{"id": 1}).Render()
	has(t, read, "set aside as stuck by scout")
	hasNot(t, read, "gave_up", "gave up")
	again := s.must(s.writer, "take", verb.Args{"queue": "research", "request_id": "b"}).Render()
	hasNot(t, again, "gave up")
}

// A queue's read showed what done means whole every time.
// To a bot a take showed it whole, a read says it is unchanged, with the
// call that shows it whole; anyone else is shown it whole.
func TestAReadSaysDoneMeansIsUnchangedSinceYourTake(t *testing.T) {
	s := newScene(t)
	s.line()
	s.must(s.sales, "add", verb.Args{"queue": "research", "payload": "Hooli"})
	whole := "done means:\n    One company. Done means a summary note under general/research/."
	has(t, s.must(s.sales, "read", verb.Args{"queue": "research"}).Render(), whole)
	s.must(s.scout, "take", verb.Args{"queue": "research", "request_id": "a"})
	s.Clock.Advance(5 * time.Minute)
	read := s.must(s.scout, "read", verb.Args{"queue": "research"}).Render()
	has(t, read, "done means: unchanged since your take at 09:00 UTC · queue op=read queue=research whole=true shows it", "takers: ")
	hasNot(t, read, "Done means a summary note")
	has(t, s.must(s.scout, "read", verb.Args{"queue": "research", "whole": true}).Render(), whole)
	has(t, s.must(s.sales, "read", verb.Args{"queue": "research"}).Render(), "done means, takers and adders: unchanged since your read at 09:00 UTC")
	s.must(s.keeper, "change", verb.Args{"queue": "research", "description": "One company. Done means a row in leads."})
	s.Clock.Advance(time.Minute)
	has(t, s.must(s.scout, "read", verb.Args{"queue": "research"}).Render(), "done means:\n    One company. Done means a row in leads.")
}

// A bot read every item one by one, then took them and was
// shown it all again. A read says so to a bot that may take.
func TestAReadSaysATakeShowsTheItems(t *testing.T) {
	s := newScene(t)
	s.line()
	s.must(s.sales, "add", verb.Args{"queue": "research", "payload": "Hooli"})
	const shows = "a take shows each item's payload and earlier results: no need to read them one by one first"
	has(t, s.must(s.scout, "read", verb.Args{"queue": "research"}).Render(), shows)
	has(t, s.must(s.scout, "read", verb.Args{"id": 1}).Render(), shows)
	s.must(s.keeper, "create", verb.Args{"name": "closed", "takers": []any{"@writer"}})
	s.must(s.sales, "add", verb.Args{"queue": "closed", "payload": "Acme"})
	hasNot(t, s.must(s.scout, "read", verb.Args{"queue": "closed"}).Render(), shows)
	s.must(s.scout, "take", verb.Args{"queue": "research", "request_id": "a"})
	hasNot(t, s.must(s.scout, "read", verb.Args{"id": 1}).Render(), shows)
}

// A bot asked for a dry run of a finish of several items.
// One works, changes nothing, and the first take and the op say so.
func TestAFinishHasADryRun(t *testing.T) {
	s := newScene(t)
	s.line()
	s.must(s.sales, "add", verb.Args{"queue": "research", "payload": "Hooli"})
	s.must(s.sales, "add", verb.Args{"queue": "research", "payload": "Initech"})
	took := s.must(s.scout, "take", verb.Args{"queue": "research", "n": 2, "request_id": "a"}).Render()
	has(t, took, "A finish is final for you; dry_run=true previews one.")
	puts := s.puts()
	dry := s.must(s.scout, "finish", verb.Args{"dry_run": true, "items": []any{
		map[string]any{"id": 1, "result": "ok", "pass": "writing"},
		map[string]any{"id": 2, "result": "ok"},
	}}).Render()
	has(t, dry, "dry run: not applied", "1 item passed on to writing")
	passed := verbtest.Read(s.World, func(ctx context.Context, conn *sql.Conn) (int, error) {
		return store.OpenQueueItems(ctx, conn, "writing")
	})
	if s.state(1) != "taken" || s.state(2) != "taken" || s.puts() != puts || passed != 0 {
		t.Fatalf("a dry run changed something: i1 %s, i2 %s, puts %d → %d, %d items in writing", s.state(1), s.state(2), puts, s.puts(), passed)
	}
	op, _ := queue.Verb.Find("finish")
	has(t, op.Summary, "Final: dry_run=true previews it.")
}

// "adders: only @sweepers" read as nobody else adding, yet
// an item sent back from the next queue arrived. Once the queue has passed
// work on, the adders line says it may come back.
func TestTheAddersLineSaysWorkMayBeSentBack(t *testing.T) {
	s := newScene(t)
	s.must(s.keeper, "create", verb.Args{"name": "vetting", "takers": []any{"@vetters"}, "adders": []any{"@sweepers"}})
	s.must(s.keeper, "create", verb.Args{"name": "outreach", "takers": []any{"@writer"}})
	s.must(s.sales, "add", verb.Args{"queue": "vetting", "payload": "Hooli"})
	const back = "with the takers and managers; work it passed on may also be sent back here ·"
	hasNot(t, s.must(s.writer, "read", verb.Args{"queue": "vetting"}).Render(), back)
	s.must(s.vetter, "take", verb.Args{"queue": "vetting", "request_id": "v"})
	s.must(s.vetter, "finish", verb.Args{"id": 1, "result": "good", "pass": "outreach"})
	has(t, s.must(s.writer, "read", verb.Args{"queue": "vetting"}).Render(), back)
}

// An item whose lease lapsed read as taken until another
// bot took it: its journey ended "taken". The journey ends with the
// lapse, and an item that lapsed on its last attempt reads as stuck from
// the lapse, not "stuck on 0001-01-01" with an earlier attempt's reason.
func TestALapsedItemSaysSoInItsJourney(t *testing.T) {
	s := newScene(t)
	s.line()
	s.must(s.sales, "add", verb.Args{"queue": "research", "payload": "Hooli"})
	s.must(s.sales, "add", verb.Args{"queue": "research", "payload": "Initech"})
	s.must(s.scout, "take", verb.Args{"queue": "research", "n": 2, "request_id": "a"})
	s.must(s.scout, "fail", verb.Args{"id": 2, "reason": "site down"})
	s.must(s.scout, "take", verb.Args{"queue": "research", "request_id": "b"})
	s.Clock.Advance(31 * time.Minute)
	one := s.must(s.writer, "read", verb.Args{"id": 1}).Render()
	has(t, one, "i1     waiting: scout's lease lapsed at 09:30:00 UTC, free to take",
		"09:30 UTC i1 research · scout's lease lapsed: free to take")
	two := s.must(s.writer, "read", verb.Args{"id": 2}).Render()
	has(t, two, "i2     stuck: scout's lease lapsed at 09:30:00 UTC on its last attempt",
		"09:30 UTC i2 research · scout's lease lapsed on its last attempt: stuck")
	hasNot(t, two, "0001-01-01")
	hasNot(t, s.must(s.writer, "read", verb.Args{"queue": "research"}).Render(), "0001-01-01")
}
