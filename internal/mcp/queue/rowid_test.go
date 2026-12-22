package queue_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/rafritts/veratheon-tyrant/internal/identity"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/record"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb/verbtest"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

// A vetter sent a lead's row id 14 as the item id and reached outreach's
// i14; the refusal read as a Grant gap (trial 19). It says the id named
// an item, not a row, and names the item the vetter holds for row 14. A
// bot that takes from no queue still gets the Grant refusal.
func TestRowIDSentAsItemID(t *testing.T) {
	s := newScene(t)
	signer, err := identity.NewPATSigner([]byte("a test signing secret of 32+ bytes"))
	if err != nil {
		t.Fatal(err)
	}
	var vals []string
	for i := 1; i <= 20; i++ {
		vals = append(vals, fmt.Sprintf("(%d, 'Biz %d')", i, i))
	}
	verbtest.Want(t, s.Do(s.A, s.keeper, record.New(signer), "sql", verb.Args{"request_id": "t1",
		"sql": "CREATE TABLE general_leads (id INTEGER PRIMARY KEY, name TEXT); INSERT INTO general_leads VALUES " + strings.Join(vals, ", ")}), obs.OK)
	s.must(s.keeper, "create", verb.Args{"name": "outreach", "takers": []any{"@sweepers"}})
	s.must(s.keeper, "create", verb.Args{"name": "vetting", "takers": []any{"@vetters"}})
	var items []any
	for i := 1; i <= 14; i++ {
		items = append(items, map[string]any{"payload": fmt.Sprintf("send %d", i)})
	}
	s.must(s.sales, "add", verb.Args{"queue": "outreach", "items": items})
	s.must(s.sales, "add", verb.Args{"queue": "vetting", "from_sql": "SELECT id, name AS title FROM general_leads WHERE id = 14"})
	s.must(s.vetter, "take", verb.Args{"queue": "vetting", "request_id": "a"})

	for _, c := range []struct {
		op   string
		args verb.Args
	}{
		{"finish", verb.Args{"id": "14", "result": "ok"}},
		{"finish", verb.Args{"items": []any{map[string]any{"id": 14, "result": "ok"}}}},
		{"finish", verb.Args{"id": "14", "result": "ok", "queue": "vetting"}},
		{"fail", verb.Args{"id": "14", "reason": "no email"}},
		{"extend", verb.Args{"id": "14"}},
		{"release", verb.Args{"id": "14"}},
	} {
		a := s.do(s.vetter, c.op, c.args)
		verbtest.Want(t, a, obs.NoWriteGrant)
		has(t, a.Render(), "id 14 is item i14 in queue outreach (not row #14 in a table); item ids are not row ids.",
			"You hold i15 in queue vetting, which references #general_leads/14: send id=15", "queue op=read id=15")
		hasNot(t, a.Render(), "Taking from queue", "desk op=file")
	}

	gap := s.do(s.scout, "finish", verb.Args{"id": "14", "result": "ok"})
	verbtest.Want(t, gap, obs.NoWriteGrant)
	has(t, gap.Render(), "Taking from queue outreach needs write on queues/outreach/")
}
