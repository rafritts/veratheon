package record

import (
	"strings"
	"testing"

	"github.com/rafritts/veratheon/internal/obs"
)

// A column the tables lack is refused with the columns they have, even
// when no name is near the one sent, and with the call put right when one
// is. A statement reading several tables names the columns of each.
func TestUnknownColumnNamesTheRealOnes(t *testing.T) {
	e := newEnv(t)
	want(t, e.sql(e.tyrant, `CREATE TABLE fin_inv (id INTEGER PRIMARY KEY, total_cents INTEGER, customer TEXT)`, "request_id", "c1"), obs.OK)
	want(t, e.sql(e.tyrant, `CREATE TABLE fin_cust (id INTEGER PRIMARY KEY, name TEXT)`, "request_id", "c2"), obs.OK)

	a := e.sql(e.tyrant, `SELECT amount_usd FROM fin_inv`)
	want(t, a, obs.BadRequest)
	has(t, a, "no such column: amount_usd", "The columns of fin_inv: id, total_cents, customer.")
	if a.Refusal.Fix != nil {
		t.Errorf("no name is near amount_usd, so no call is offered: %s", a.Render())
	}

	a = e.sql(e.tyrant, `SELECT c.nmae, sum(i.total_cents) FROM fin_inv i JOIN fin_cust c ON c.id = i.id GROUP BY c.nmae`)
	want(t, a, obs.BadRequest)
	has(t, a, "The columns of the tables it names: fin_inv (id, total_cents, customer); fin_cust (id, name).",
		"closest: name", `fix:     record op=sql sql="SELECT c.name, sum(i.total_cents) FROM fin_inv i JOIN fin_cust c ON c.id = i.id GROUP BY c.name"`)

	// SQLite words an INSERT's unknown column differently; a write's call
	// carries a request_id.
	a = e.sql(e.tyrant, `INSERT INTO fin_inv (totl_cents) VALUES (5)`, "request_id", "w1")
	want(t, a, obs.BadRequest)
	has(t, a, "has no column named totl_cents", "closest: total_cents",
		`fix:     record op=sql sql="INSERT INTO fin_inv (total_cents) VALUES (5)" request_id=w1`)
	if strings.Count(a.Render(), "fin_cust") != 0 {
		t.Errorf("only the tables the statement names: %s", a.Render())
	}
}
