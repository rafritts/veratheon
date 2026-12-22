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

// A sweeper built items= by hand from a query's result. from_sql= makes
// an item of each row the select returns, under the caller's Grants.
func TestAddFromSQLMakesAnItemOfEachRow(t *testing.T) {
	s := newScene(t)
	s.line()
	signer, err := identity.NewPATSigner([]byte("a test signing secret of 32+ bytes"))
	if err != nil {
		t.Fatal(err)
	}
	rec := record.New(signer)
	var vals []string
	for i := 1; i <= 101; i++ {
		vals = append(vals, fmt.Sprintf("(%d, 'Biz %d', %d)", i, i, i%2))
	}
	verbtest.Want(t, s.Do(s.A, s.keeper, rec, "sql", verb.Args{"request_id": "t1",
		"sql": "CREATE TABLE general_leads (id INTEGER PRIMARY KEY, name TEXT, open INT); INSERT INTO general_leads VALUES " + strings.Join(vals, ", ")}), obs.OK)

	added := s.must(s.sales, "add", verb.Args{"queue": "research", "from_sql": "SELECT id, name AS title, open FROM general_leads WHERE id <= 3"}).Render()
	has(t, added, "queue add research  i1, i2, i3", "references: 3 found across 3 items")
	took := s.must(s.scout, "take", verb.Args{"queue": "research", "request_id": "a"}).Render()
	has(t, took, "key general_leads/1", "title: Biz 1", `{"row": "#general_leads/1", "open": 1}`)
	// The same rows again add nothing: the id is the key.
	again := s.must(s.sales, "add", verb.Args{"queue": "research", "from_sql": "SELECT id, name AS title FROM general_leads WHERE id <= 3"}).Render()
	has(t, again, "already")

	big := s.do(s.sales, "add", verb.Args{"queue": "research", "from_sql": "SELECT id FROM general_leads"})
	verbtest.Want(t, big, obs.TooLarge)
	has(t, big.Render(), "The select returns 101 rows, and one add takes at most 100")
	noID := s.do(s.sales, "add", verb.Args{"queue": "research", "from_sql": "SELECT name FROM general_leads WHERE id <= 3"})
	verbtest.Want(t, noID, obs.BadRequest)
	has(t, noID.Render(), "needs a column named id")
	write := s.do(s.sales, "add", verb.Args{"queue": "research", "from_sql": "DELETE FROM general_leads"})
	verbtest.Want(t, write, obs.BadRequest)
	has(t, write.Render(), "takes one SELECT, which only reads")
	none := s.must(s.sales, "add", verb.Args{"queue": "research", "from_sql": "SELECT id FROM general_leads WHERE id > 500"}).Render()
	has(t, none, "the select returned no rows")
	verbtest.Want(t, s.do(s.sales, "add", verb.Args{"queue": "research", "from_sql": "SELECT id FROM general_leads", "payload": "x"}), obs.BadRequest)
}
