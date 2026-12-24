package record

import (
	"fmt"
	"strings"
	"testing"

	"github.com/rafritts/veratheon/internal/mcp/verb"
	"github.com/rafritts/veratheon/internal/obs"
	"github.com/rafritts/veratheon/internal/storage/memstore"
)

// dump is every fin_ table's rows, in a fixed order, as text.
func (e *env) dump() string {
	e.t.Helper()
	var b strings.Builder
	for _, t := range e.query(`SELECT name FROM sqlite_schema WHERE type = 'table' AND name LIKE 'fin\_%' ESCAPE '\' ORDER BY name`) {
		name := t[0].(string)
		fmt.Fprintf(&b, "%s:", name)
		for _, r := range e.query(`SELECT * FROM "` + name + `" ORDER BY 1`) {
			fmt.Fprintf(&b, " %v", r)
		}
		b.WriteByte('\n')
	}
	return b.String()
}

func TestUndoPutsEveryKindOfChangeBackExactly(t *testing.T) {
	e := newEnv(t)
	for i, q := range []string{
		`CREATE TABLE fin_a (id INTEGER PRIMARY KEY, v TEXT UNIQUE, n INT)`,
		`CREATE TABLE fin_c (a TEXT, b INT, note TEXT, PRIMARY KEY (b, a))`,
		`CREATE TABLE fin_w (region TEXT, year INT, total REAL, PRIMARY KEY (region, year)) WITHOUT ROWID`,
		`CREATE TABLE fin_child (id INTEGER PRIMARY KEY, a_id INT REFERENCES fin_a(id) ON DELETE CASCADE)`,
		`CREATE TABLE fin_nokey (x TEXT, y BLOB)`,
		`INSERT INTO fin_a VALUES (1, 'x', 10), (2, 'y', 20); INSERT INTO fin_child VALUES (10, 1), (11, 1), (12, 2);
		 INSERT INTO fin_w VALUES ('north', 2025, 1.5), ('south', 2025, 2); INSERT INTO fin_c VALUES ('a', 1, 'n');
		 INSERT INTO fin_nokey VALUES ('t', x'00ff'), ('u', NULL)`,
	} {
		e.ok(e.sql(e.tyrant, q, "request_id", fmt.Sprintf("s%d", i)))
	}
	cases := []struct{ name, sql string }{
		{"insert", `INSERT INTO fin_a (id, v, n) VALUES (3, 'z', 30), (4, 'w', NULL)`},
		{"update", `UPDATE fin_a SET n = n + 1 WHERE id = 2`},
		{"upsert that updates", `INSERT INTO fin_a (id, v, n) VALUES (2, 'y2', 0) ON CONFLICT (id) DO UPDATE SET v = excluded.v`},
		{"replace with a cascade", `INSERT OR REPLACE INTO fin_a (id, v, n) VALUES (1, 'q', 5)`},
		{"cascading delete", `DELETE FROM fin_a WHERE id = 2`},
		{"without rowid replace", `REPLACE INTO fin_w VALUES ('north', 2025, 9)`},
		{"without rowid key change", `UPDATE fin_w SET year = 2026 WHERE region = 'south'`},
		{"composite key", `INSERT INTO fin_c VALUES ('b', 2, 'm'); UPDATE fin_c SET note = 'k' WHERE a = 'a'`},
		{"rowid and a blob", `DELETE FROM fin_nokey WHERE x = 't'; UPDATE fin_nokey SET y = x'01' WHERE x = 'u'`},
		{"a row changed twice and its key moved", `UPDATE fin_c SET note = 'z' WHERE a = 'a'; UPDATE fin_c SET b = 5 WHERE a = 'a'`},
	}
	for i, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			before := e.dump()
			a := e.ok(e.sql(e.tyrant, c.sql, "request_id", fmt.Sprintf("c%d", i)))
			after := e.dump()
			if after == before {
				t.Fatal("the change changed nothing")
			}
			u := e.ok(e.do(e.a, e.tyrant, "undo", verb.Args{"change": changeOf(t, a), "request_id": fmt.Sprintf("u%d", i)}))
			if got := e.dump(); got != before {
				t.Fatalf("after undo:\n%s\nwant:\n%s\n%s", got, before, u.Render())
			}
			// Undo of the undo makes the change again.
			uu := e.ok(e.do(e.a, e.tyrant, "undo", verb.Args{"change": changeOf(t, u), "request_id": fmt.Sprintf("uu%d", i)}))
			if got := e.dump(); got != after {
				t.Fatalf("after undo of the undo:\n%s\nwant:\n%s", got, after)
			}
			// Leave the tables as they were for the next case.
			e.ok(e.do(e.a, e.tyrant, "undo", verb.Args{"change": changeOf(t, uu), "request_id": fmt.Sprintf("uuu%d", i)}))
			if got := e.dump(); got != before {
				t.Fatalf("after the third undo:\n%s\nwant:\n%s", got, before)
			}
		})
	}
}

func TestUndoLeavesRowsThatMovedOnAndListsThem(t *testing.T) {
	e := newEnv(t)
	e.ok(e.sql(e.tyrant, `CREATE TABLE fin_leads (id INTEGER PRIMARY KEY, name TEXT, status TEXT)`, "request_id", "c"))
	a := e.ok(e.sql(e.tyrant, `INSERT INTO fin_leads (id, name, status) VALUES (1, 'a', 'open'), (2, 'b', 'open'), (3, 'c', 'open')`, "request_id", "i"))
	c := changeOf(t, a)
	e.clock.Advance(60e9)
	e.ok(e.sql(e.human, `UPDATE fin_leads SET status = 'won' WHERE id = 2`, "request_id", "s"))
	e.clock.Advance(60e9)

	dry := e.ok(e.do(e.a, e.tyrant, "undo", verb.Args{"table": "fin_leads", "dry_run": true}))
	golden(t, "undo_dry_run", dry)
	if n := e.one(`SELECT count(*) FROM fin_leads`); n != 3 {
		t.Fatalf("a dry run changed rows: %d", n)
	}
	u := e.ok(e.do(e.a, e.tyrant, "undo", verb.Args{"table": "fin_leads", "request_id": "u"}))
	golden(t, "undo_left_alone", u)
	has(t, u, "record op=undo change=", "1 row left alone", "fin_leads id=2: changed since by human", "record op=history table=fin_leads row=2")
	if got := e.query(`SELECT id, status FROM fin_leads`); len(got) != 1 || got[0][1] != "won" {
		t.Fatalf("rows after undo: %v", got)
	}
	_ = c
	// Every row has moved on now: nothing to take back.
	e.clock.Advance(60e9)
	again := e.do(e.a, e.tyrant, "undo", verb.Args{"change": c, "request_id": "u2"})
	want(t, again, obs.Conflict)
	has(t, again, "left alone")
}

func TestUndoOfAnotherCallersChangeNeedsHuman(t *testing.T) {
	e := newEnv(t)
	leads(e, 2)
	a := e.ok(e.sql(e.human, `UPDATE fin_leads SET status = 'x' WHERE id = 1`, "request_id", "u"))
	r := e.do(e.a, e.tyrant, "undo", verb.Args{"change": changeOf(t, a), "request_id": "s"})
	want(t, r, obs.Conflict)
	has(t, r, "made by human", "Only the human can undo someone else's change")
	b := e.ok(e.sql(e.tyrant, `UPDATE fin_leads SET status = 'y' WHERE id = 2`, "request_id", "u2"))
	e.ok(e.do(e.a, e.human, "undo", verb.Args{"change": changeOf(t, b), "request_id": "h"}))
	if got := e.query(`SELECT status FROM fin_leads WHERE id = 2`); got[0][0] != "open" {
		t.Fatalf("status %v", got)
	}
}

func TestUndoOfACreatedTableDropsIt(t *testing.T) {
	e := newEnv(t)
	a := e.ok(e.sql(e.tyrant, `CREATE TABLE fin_tmp (id INTEGER PRIMARY KEY); INSERT INTO fin_tmp VALUES (1), (2)`, "request_id", "c"))
	marked := e.marked()
	u := e.ok(e.do(e.a, e.tyrant, "undo", verb.Args{"change": changeOf(t, a), "request_id": "u"}))
	has(t, u, "dropped fin_tmp, which that change created", "marked copy: kept just before this change")
	if n := e.one(`SELECT count(*) FROM sqlite_schema WHERE name = 'fin_tmp'`); n != 0 {
		t.Fatal("the table is still there")
	}
	if e.marked() != marked+1 {
		t.Fatal("no marked copy before the drop")
	}
}

func TestUndoRefusesWhatWouldCascadeIntoNewerRows(t *testing.T) {
	e := newEnv(t)
	e.ok(e.sql(e.tyrant, `CREATE TABLE fin_p (id INTEGER PRIMARY KEY); CREATE TABLE fin_k (id INTEGER PRIMARY KEY, p INT REFERENCES fin_p(id) ON DELETE CASCADE)`, "request_id", "c"))
	a := e.ok(e.sql(e.tyrant, `INSERT INTO fin_p VALUES (1)`, "request_id", "p"))
	e.ok(e.sql(e.tyrant, `INSERT INTO fin_k VALUES (5, 1)`, "request_id", "k"))
	before := e.dump()
	r := e.do(e.a, e.tyrant, "undo", verb.Args{"change": changeOf(t, a), "request_id": "u"})
	want(t, r, obs.Conflict)
	has(t, r, "would also change 1 other row (fin_k id=5)")
	if e.dump() != before {
		t.Fatal("a refused undo changed rows")
	}
}

func TestUndoSurvivesARefusedUpload(t *testing.T) {
	e := newEnv(t)
	leads(e, 3)
	a := e.ok(e.sql(e.tyrant, `UPDATE fin_leads SET status = 'z' WHERE id > 0`, "request_id", "u"))
	e.store.Fail(memstore.OpPut, 1, obs.PushRefused)
	e.ok(e.do(e.a, e.tyrant, "undo", verb.Args{"change": changeOf(t, a), "request_id": "x"}))
	if n := e.one(`SELECT count(*) FROM fin_leads WHERE status <> 'z'`); n != 3 {
		t.Fatalf("%d rows back", n)
	}
	if n := e.one(`SELECT count(*) FROM v_sql_writes WHERE kind = 'undo'`); n != 1 {
		t.Fatalf("%d undo changes recorded", n)
	}
	if n := e.one(`SELECT count(*) FROM v_row_changes WHERE request_id = 'x'`); n != 3 {
		t.Fatalf("%d row changes recorded for the undo", n)
	}
}

func TestUndoNeedsARequestID(t *testing.T) {
	e := newEnv(t)
	leads(e, 1)
	a := e.ok(e.sql(e.tyrant, `UPDATE fin_leads SET status = 'z' WHERE id = 1`, "request_id", "u"))
	r := e.do(e.a, e.tyrant, "undo", verb.Args{"change": changeOf(t, a)})
	want(t, r, obs.BadRequest)
	has(t, r, "carries a request_id you choose")
}

func TestNoUndoWhenHistoryIsOff(t *testing.T) {
	e := newEnv(t)
	leads(e, 1)
	set := e.library(historySetOp, e.tyrant, verb.Args{"table": "fin_leads", "history": "off"})
	has(t, set, "row history of fin_leads is off", "undo:       library op=describe table=fin_leads history=on")
	a := e.ok(e.sql(e.tyrant, `UPDATE fin_leads SET status = 'z' WHERE id = 1`, "request_id", "u"))
	has(t, a, "undo:       row history is off for fin_leads")
	if n := e.one(`SELECT count(*) FROM v_row_changes WHERE request_id = 'u'`); n != 0 {
		t.Fatal("rows recorded with history off")
	}
	h := e.do(e.a, e.tyrant, "history", verb.Args{"table": "fin_leads"})
	has(t, h, "row history off", "history off")
}
