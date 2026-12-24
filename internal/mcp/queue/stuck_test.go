package queue_test

import (
	"context"
	"database/sql"
	"testing"

	"github.com/rafritts/veratheon/internal/mcp/queue"
	"github.com/rafritts/veratheon/internal/mcp/verb"
	"github.com/rafritts/veratheon/internal/mcp/verb/verbtest"
)

// A take names the call that lists stuck items and the call that puts one
// back; queue op=read state=stuck without queue= lists every queue's stuck
// pile with why, who and when; the plate offers it.
func TestTheStuckPileIsOneCallAway(t *testing.T) {
	s := newScene(t)
	s.line()
	s.must(s.human, "add", verb.Args{"queue": "research", "payload": "Hooli"})
	s.must(s.human, "add", verb.Args{"queue": "writing", "payload": "Initech"})
	s.must(s.human, "add", verb.Args{"queue": "research", "payload": "Umbrella"})
	s.must(s.tyrant, "take", verb.Args{"queue": "research", "request_id": "a"})
	s.must(s.tyrant, "fail", verb.Args{"id": "1", "reason": "the site is gone", "retry": false})
	s.must(s.human, "take", verb.Args{"queue": "writing", "request_id": "b"})
	s.must(s.human, "fail", verb.Args{"id": "2", "reason": "no notes to write from", "retry": false})

	took := s.must(s.tyrant, "take", verb.Args{"queue": "research", "request_id": "c"}).Render()
	has(t, took, "stuck pile: 1 item: queue op=read queue=research state=stuck lists them; queue op=requeue id=… why=… puts one back")

	all := s.must(s.human, "read", verb.Args{"state": "stuck"}).Render()
	has(t, all, "stuck: 2 items in 2 queues",
		"research (1):", `i1     stuck just now: "the site is gone" · set aside by tyrant at 09:00 UTC`,
		"writing (1):", `i2     stuck just now: "no notes to write from" · set aside by you at 09:00 UTC`,
		"fill in: queue op=requeue id=1 why=…")
	has(t, s.must(s.human, "list", verb.Args{}).Render(), "queue op=read state=stuck")
	plate := verbtest.Read(s.World, func(ctx context.Context, conn *sql.Conn) (string, error) {
		p, _, err := queue.Plate(ctx, conn, tyrantCaller(), s.Clock.Now())
		return p, err
	})
	has(t, plate, "stuck: research 1 · writing 1 · queue op=read state=stuck")
}
