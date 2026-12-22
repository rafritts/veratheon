package record

import (
	"fmt"
	"testing"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

// A kept change's answer is stored for replay, so its Outcome carries the
// rows the change returned only as far as its body shows them, each
// integer whole; a read carries its rows too.
func TestOutcomeCarriesTheRowsItsBodyShows(t *testing.T) {
	e := newEnv(t)
	want(t, e.sql(e.fin, `CREATE TABLE fin_leads (id INTEGER PRIMARY KEY, n INTEGER)`, "request_id", "r1"), obs.OK)

	a := e.sql(e.fin, `INSERT INTO fin_leads (n) VALUES (9007199254740993) RETURNING id, n`, "request_id", "r2")
	want(t, a, obs.OK)
	has(t, a, "9007199254740993")
	o, ok, err := answer.DataOf[Outcome](a)
	if err != nil || !ok || o.Kind != "changed" || len(o.Tables) != 1 || o.Undo == "" {
		t.Fatalf("change: %+v ok=%v err=%v", o, ok, err)
	}
	if len(o.Columns) != 2 || len(o.Rows) != 1 || string(o.Rows[0][1]) != "9007199254740993" || o.Total != 1 {
		t.Fatalf("a kept change's returned rows: %s", a.Data)
	}
	if k, _, _ := answer.DataOf[Kept](a); k.Undo != o.Undo {
		t.Fatalf("Kept %q, Outcome %q", k.Undo, o.Undo)
	}

	r := e.sql(e.fin, `SELECT n FROM fin_leads`)
	want(t, r, obs.OK)
	o, ok, err = answer.DataOf[Outcome](r)
	if err != nil || !ok || o.Kind != "rows" || len(o.Rows) != 1 || string(o.Rows[0][0]) != "9007199254740993" {
		t.Fatalf("read: %+v ok=%v err=%v", o, ok, err)
	}

	kept, _, _ := answer.DataOf[Kept](a)
	u := e.do(e.machine(), e.fin, "undo", verb.Args{"change": kept.Undo, "request_id": "r3"})
	want(t, u, obs.OK)
	if k, ok, _ := answer.DataOf[Kept](u); !ok || k.Undo == "" || k.Undo == kept.Undo {
		t.Fatalf("undo's change: %+v", k)
	}
}

// A change returning more rows than its body shows keeps no more of them
// in its Data than the body shows, and says how many there were.
func TestKeptChangeRowsAreCappedByItsBody(t *testing.T) {
	e := newEnv(t)
	want(t, e.sql(e.fin, `CREATE TABLE fin_wide (id INTEGER PRIMARY KEY, v TEXT)`, "request_id", "r1"), obs.OK)
	a := e.sql(e.fin, `WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i < 150) INSERT INTO fin_wide (v) SELECT printf('%0200d', i) FROM n RETURNING id, v`, "request_id", "r2")
	want(t, a, obs.OK)
	o, _, err := answer.DataOf[Outcome](a)
	if err != nil || o.Total != 150 {
		t.Fatalf("outcome: total %d err %v", o.Total, err)
	}
	if len(o.Rows) == 0 || len(o.Rows) >= 150 {
		t.Fatalf("a kept change's Data holds %d of 150 rows", len(o.Rows))
	}
	has(t, a, fmt.Sprintf("returned %d rows", len(o.Rows)))
}
