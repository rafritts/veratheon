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
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// A bot read items whose leases had lapsed as held and left
// them. A list of what is taken names them as lapsed and free to take,
// and every count of waiting work says how many lapsed.
func TestALapsedLeaseIsToldApartFromALiveHold(t *testing.T) {
	s := newScene(t)
	s.line()
	for _, c := range []string{"Hooli", "Initech", "Umbrella"} {
		s.must(s.sales, "add", verb.Args{"queue": "research", "payload": c})
	}
	s.must(s.scout, "take", verb.Args{"queue": "research", "n": 2, "request_id": "a"})
	s.Clock.Advance(31 * time.Minute)
	s.must(s.writer, "take", verb.Args{"queue": "research", "request_id": "b"})

	taken := s.must(s.writer, "read", verb.Args{"queue": "research", "state": "taken"}).Render()
	// The take picked up i1, the oldest; i2 is still lapsed, i3 was never
	// taken and is not listed as taken.
	has(t, taken, "i1     taken by you, lease until",
		"i2     waiting: scout's lease lapsed at 09:30:00 UTC, free to take",
		"2 waiting (1 from lapsed leases, free to take)")
	hasNot(t, taken, "i3 ")
	has(t, s.must(s.writer, "list", verb.Args{}).Render(), "2 waiting (1 from lapsed leases, free to take), oldest")
	plate := verbtest.Read(s.World, func(ctx context.Context, conn *sql.Conn) (string, error) {
		p, _, err := queue.Plate(ctx, conn, workspace.Caller{ID: "p_writer", Name: "writer", Kind: store.KindBot, Rank: store.RankWorking, Groups: []string{"everyone"}}, s.Clock.Now())
		return p, err
	})
	has(t, plate, "research 2 waiting (oldest", "; 1 from lapsed leases, free to take)")
}
