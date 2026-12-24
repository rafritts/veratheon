package queue_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/rafritts/veratheon/internal/mcp/record"
	"github.com/rafritts/veratheon/internal/mcp/verb"
	"github.com/rafritts/veratheon/internal/mcp/verb/verbtest"
	"github.com/rafritts/veratheon/internal/obs"
)

// Sending a table row id 14 as the item id lands on an unheld item i14;
// the refusal says the id named an item, not a row, and names the held item
// referencing row 14.
func TestRowIDSentAsItemID(t *testing.T) {
	s := newScene(t)
	var vals []string
	for i := 1; i <= 20; i++ {
		vals = append(vals, fmt.Sprintf("(%d, 'Biz %d')", i, i))
	}
	verbtest.Want(t, s.Do(s.A, s.tyrant, record.New(verbtest.ConfirmKey), "sql", verb.Args{"request_id": "t1",
		"sql": "CREATE TABLE general_leads (id INTEGER PRIMARY KEY, name TEXT); INSERT INTO general_leads VALUES " + strings.Join(vals, ", ")}), obs.OK)
	s.must(s.human, "create", verb.Args{"name": "outreach"})
	s.must(s.human, "create", verb.Args{"name": "vetting"})
	var items []any
	for i := 1; i <= 14; i++ {
		items = append(items, map[string]any{"payload": fmt.Sprintf("send %d", i)})
	}
	s.must(s.human, "add", verb.Args{"queue": "outreach", "items": items})
	s.must(s.human, "add", verb.Args{"queue": "vetting", "from_sql": "SELECT id, name AS title FROM general_leads WHERE id = 14"})
	s.must(s.tyrant, "take", verb.Args{"queue": "vetting", "request_id": "a"})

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
		a := s.do(s.tyrant, c.op, c.args)
		verbtest.Want(t, a, obs.Conflict)
		has(t, a.Render(), "id 14 is item i14 in queue outreach (not row #14 in a table); item ids are not row ids.",
			"You hold i15 in queue vetting, which references #general_leads/14: send id=15", "queue op=read id=15")
	}

	// Without a matching held item, an ordinary unheld-item refusal is returned.
	plain := s.do(s.tyrant, "finish", verb.Args{"id": "1", "result": "ok"})
	verbtest.Want(t, plain, obs.Conflict)
	has(t, plain.Render(), "You do not hold i1, so you cannot finish it: take it first.")
}
