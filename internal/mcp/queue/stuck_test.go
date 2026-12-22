package queue_test

import (
	"context"
	"database/sql"
	"testing"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/queue"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb/verbtest"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// A take said "stuck pile: 2 items" and nothing of where
// they were or what to do. The take names the call that lists them (and,
// for a manager, the requeue); queue op=read state=stuck without queue=
// lists every queue's stuck pile with why, who and when; the Chief of
// Staff's plate offers it.
func TestTheStuckPileIsOneCallAway(t *testing.T) {
	s := newScene(t)
	s.line()
	s.must(s.sales, "add", verb.Args{"queue": "research", "payload": "Hooli"})
	s.must(s.sales, "add", verb.Args{"queue": "writing", "payload": "Initech"})
	s.must(s.sales, "add", verb.Args{"queue": "research", "payload": "Umbrella"})
	s.must(s.scout, "take", verb.Args{"queue": "research", "request_id": "a"})
	s.must(s.scout, "fail", verb.Args{"id": "1", "reason": "the site is gone", "retry": false})
	s.must(s.writer, "take", verb.Args{"queue": "writing", "request_id": "b"})
	s.must(s.writer, "fail", verb.Args{"id": "2", "reason": "no notes to write from", "retry": false})

	took := s.must(s.scout, "take", verb.Args{"queue": "research", "request_id": "c"}).Render()
	has(t, took, "stuck pile: 1 item: queue op=read queue=research state=stuck lists them")
	hasNot(t, took, "puts one back")
	s.must(s.scout, "release", verb.Args{"id": "3"})
	took = s.must(s.keeper, "take", verb.Args{"queue": "research", "request_id": "d"}).Render()
	has(t, took, "state=stuck lists them; queue op=requeue id=… why=… puts one back")

	all := s.must(s.cos, "read", verb.Args{"state": "stuck"}).Render()
	has(t, all, "stuck: 2 items in 2 queues you see",
		"research (1):", `i1     stuck just now: "the site is gone" · set aside by scout at 09:00 UTC`,
		"writing (1):", `i2     stuck just now: "no notes to write from" · set aside by writer at 09:00 UTC`,
		"fill in: queue op=requeue id=1 why=…")
	has(t, s.must(s.cos, "list", verb.Args{}).Render(), "queue op=read state=stuck")
	plate := verbtest.Read(s.World, func(ctx context.Context, conn *sql.Conn) (string, error) {
		p, _, err := queue.Plate(ctx, conn, workspace.Caller{ID: "p_chief", Name: "chief", Kind: store.KindBot, Rank: store.RankChiefOfStaff, Groups: []string{"everyone"}}, s.Clock.Now())
		return p, err
	})
	has(t, plate, "stuck in queues you manage: research 1 · writing 1 · queue op=read state=stuck")
	has(t, s.must(s.scout, "read", verb.Args{"state": "stuck"}).Render(), "stuck: 2 items", "next:   queue op=read id=1")
}
