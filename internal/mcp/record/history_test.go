package record

import (
	"fmt"
	"strings"
	"testing"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/storage/memstore"
)

// changesOf lists the recorded row changes of one call as
// "table op key old new", in order.
func (e *env) changesOf(rid string) []string {
	e.t.Helper()
	var out []string
	for _, r := range e.query(`SELECT tbl, op, row_key, coalesce(old_values, '-'), coalesce(new_values, '-')
		FROM v_row_changes WHERE request_id = ? ORDER BY id`, rid) {
		out = append(out, fmt.Sprintf("%v %v %v %v %v", r...))
	}
	return out
}

func TestRowChangesAreRecordedExactly(t *testing.T) {
	e := newEnv(t)
	for i, q := range []string{
		`CREATE TABLE fin_a (id INTEGER PRIMARY KEY, v TEXT UNIQUE, n INT)`,
		`CREATE TABLE fin_c (a TEXT, b INT, note TEXT, PRIMARY KEY (b, a))`,
		`CREATE TABLE fin_w (region TEXT, year INT, total REAL, PRIMARY KEY (region, year)) WITHOUT ROWID`,
		`CREATE TABLE fin_child (id INTEGER PRIMARY KEY, a_id INT REFERENCES fin_a(id) ON DELETE CASCADE)`,
		`CREATE TABLE fin_nokey (x TEXT, y BLOB)`,
	} {
		want(t, e.sql(e.fin, q, "request_id", fmt.Sprintf("c%d", i)), obs.OK)
	}
	cases := []struct {
		name, sql string
		want      []string
	}{
		{"insert, several rows", `INSERT INTO fin_a (id, v, n) VALUES (1, 'x', 10), (2, 'y', 20)`, []string{
			`fin_a insert {"id":1} - {"id":1,"v":"x","n":10}`,
			`fin_a insert {"id":2} - {"id":2,"v":"y","n":20}`,
		}},
		{"children", `INSERT INTO fin_child VALUES (10, 1), (11, 1), (12, 2)`, []string{
			`fin_child insert {"id":10} - {"id":10,"a_id":1}`,
			`fin_child insert {"id":11} - {"id":11,"a_id":1}`,
			`fin_child insert {"id":12} - {"id":12,"a_id":2}`,
		}},
		{"update", `UPDATE fin_a SET n = n + 1 WHERE id = 2`, []string{
			`fin_a update {"id":2} {"id":2,"v":"y","n":20} {"id":2,"v":"y","n":21}`,
		}},
		{"upsert that updates", `INSERT INTO fin_a (id, v, n) VALUES (2, 'y2', 0) ON CONFLICT (id) DO UPDATE SET v = excluded.v`, []string{
			`fin_a update {"id":2} {"id":2,"v":"y","n":21} {"id":2,"v":"y2","n":21}`,
		}},
		{"insert or replace, with a cascade", `INSERT OR REPLACE INTO fin_a (id, v, n) VALUES (1, 'z', 5)`, []string{
			`fin_a delete {"id":1} {"id":1,"v":"x","n":10} -`,
			`fin_child delete {"id":10} {"id":10,"a_id":1} -`,
			`fin_child delete {"id":11} {"id":11,"a_id":1} -`,
			`fin_a insert {"id":1} - {"id":1,"v":"z","n":5}`,
		}},
		{"cascading delete", `DELETE FROM fin_a WHERE id = 2`, []string{
			`fin_a delete {"id":2} {"id":2,"v":"y2","n":21} -`,
			`fin_child delete {"id":12} {"id":12,"a_id":2} -`,
		}},
		{"without rowid", `INSERT INTO fin_w VALUES ('north', 2025, 1.5), ('south', 2025, 2)`, []string{
			`fin_w insert {"region":"north","year":2025} - {"region":"north","year":2025,"total":1.5}`,
			`fin_w insert {"region":"south","year":2025} - {"region":"south","year":2025,"total":2}`,
		}},
		{"without rowid replace", `REPLACE INTO fin_w VALUES ('north', 2025, 9)`, []string{
			`fin_w delete {"region":"north","year":2025} {"region":"north","year":2025,"total":1.5} -`,
			`fin_w insert {"region":"north","year":2025} - {"region":"north","year":2025,"total":9}`,
		}},
		{"without rowid key change", `UPDATE fin_w SET year = 2026 WHERE region = 'south'`, []string{
			`fin_w update {"region":"south","year":2025} {"region":"south","year":2025,"total":2} {"region":"south","year":2026,"total":2}`,
		}},
		{"composite key, in key order", `INSERT INTO fin_c VALUES ('a', 1, 'n')`, []string{
			`fin_c insert {"b":1,"a":"a"} - {"a":"a","b":1,"note":"n"}`,
		}},
		{"no key, a blob", `INSERT INTO fin_nokey VALUES ('t', x'00ff')`, []string{
			`fin_nokey insert {"rowid":1} - {"x":"t","y":{"blob_hex":"00ff"}}`,
		}},
		{"several statements", `UPDATE fin_c SET note = 'm'; DELETE FROM fin_nokey WHERE x = 't'`, []string{
			`fin_c update {"b":1,"a":"a"} {"a":"a","b":1,"note":"n"} {"a":"a","b":1,"note":"m"}`,
			`fin_nokey delete {"rowid":1} {"x":"t","y":{"blob_hex":"00ff"}} -`,
		}},
	}
	for i, c := range cases {
		rid := fmt.Sprintf("h%d", i)
		a := e.sql(e.fin, c.sql, "request_id", rid, "confirm", "")
		if a.Code() == obs.NeedsConfirm {
			a = e.sql(e.fin, c.sql, "request_id", rid+"b", "confirm", codeOf(t, a))
			rid += "b"
		}
		want(t, a, obs.OK)
		got := e.changesOf(rid)
		if strings.Join(got, "\n") != strings.Join(c.want, "\n") {
			t.Errorf("%s:\ngot\n  %s\nwant\n  %s", c.name, strings.Join(got, "\n  "), strings.Join(c.want, "\n  "))
		}
		if n := e.one(`SELECT count(DISTINCT principal_id || at) FROM v_row_changes WHERE request_id = ? AND principal_id = 'p_finance-bot'`, rid); len(c.want) > 0 && n != 1 {
			t.Errorf("%s: who and when not recorded once per call", c.name)
		}
	}
	if n := e.one(`SELECT count(*) FROM v_sql_writes WHERE statement LIKE 'INSERT OR REPLACE%' AND rows_changed = 4`); n != 1 {
		t.Fatal("the statement text is not kept")
	}
}

func TestShapeChangesAreRecorded(t *testing.T) {
	e := newEnv(t)
	want(t, e.sql(e.fin, `CREATE TABLE fin_a (id INTEGER PRIMARY KEY, v TEXT)`, "request_id", "c"), obs.OK)
	a := e.sql(e.fin, `ALTER TABLE fin_a ADD COLUMN grade TEXT; CREATE INDEX fin_a_v ON fin_a (v)`, "request_id", "s")
	want(t, a, obs.OK)
	has(t, a, "alter table fin_a: now (id INTEGER key, v TEXT, grade TEXT)", "adds index fin_a_v ON fin_a (v)", "who else reads fin_a: ")
	if strings.Count(a.Render(), "(id INTEGER key, v TEXT, grade TEXT)") != 1 {
		t.Fatalf("the shape is said more than once:\n%s", a.Render())
	}
	rows := e.query(`SELECT kind, shape_before, shape_after FROM v_schema_changes WHERE request_id = 's' ORDER BY id`)
	if len(rows) != 2 || rows[0][0] != "alter_table" || rows[1][0] != "create_index" {
		t.Fatalf("shape changes: %v", rows)
	}
	if !strings.Contains(rows[1][2].(string), "CREATE INDEX fin_a_v") || strings.Contains(rows[1][1].(string), "CREATE INDEX") {
		t.Fatalf("index not in the shape after: %v", rows[1])
	}
}

func TestARefusedUploadLeavesOneSetOfRowChanges(t *testing.T) {
	e := newEnv(t)
	want(t, e.sql(e.fin, `CREATE TABLE fin_a (id INTEGER PRIMARY KEY, v TEXT)`, "request_id", "c"), obs.OK)
	e.store.Fail(memstore.OpPut, 1, obs.PushRefused)
	want(t, e.sql(e.fin, `INSERT INTO fin_a (v) VALUES ('a'), ('b')`, "request_id", "i"), obs.OK)
	if n := e.one(`SELECT count(*) FROM v_row_changes WHERE request_id = 'i'`); n != 2 {
		t.Fatalf("%d row changes, want 2", n)
	}
	if n := e.one(`SELECT count(*) FROM v_sql_writes WHERE request_id = 'i'`); n != 1 {
		t.Fatalf("%d statement records, want 1", n)
	}
	if n := e.one(`SELECT count(*) FROM fin_a`); n != 2 {
		t.Fatalf("%d rows, want 2", n)
	}
}

func TestAGuardedUpdateThatLostTheRaceSaysSo(t *testing.T) {
	e := newEnv(t)
	leads(e, 2)
	a := e.sql(e.fin, `UPDATE fin_leads SET status = 'mine' WHERE id = 1 AND status = 'open'`, "request_id", "u")
	want(t, a, obs.OK)
	has(t, a, "0 rows changed", "someone may have changed them first")
}

func TestRecentNamesOtherWriters(t *testing.T) {
	e := newEnv(t)
	leads(e, 4)
	e.setup(`INSERT INTO v_grants (principal_id, level, on_kind, target, made_at) VALUES ('p_sales-bot', 'write', 'table', 'fin_leads', '2026-11-26T09:00:00.000Z')`)
	want(t, e.sql(e.sales, `UPDATE fin_leads SET status = 'x' WHERE id = 1`, "request_id", "s"), obs.OK)
	e.clock.Advance(2 * 60e9)
	a := e.sql(e.fin, `UPDATE fin_leads SET status = 'y' WHERE id = 2`, "request_id", "f")
	has(t, a, "recent:", "sales-bot changed 1 row of fin_leads 2 minutes ago")
}

// A table created with its index says its shape once, names the index by
// its statement, and offers each next call once: a receipt once said the
// shape twice and named the index with the whole table's shape.
func TestCreateWithAnIndexSaysEachThingOnce(t *testing.T) {
	e := newEnv(t)
	a := e.sql(e.fin, `CREATE TABLE fin_t (id INTEGER PRIMARY KEY, status TEXT); CREATE INDEX fin_t_status ON fin_t (status)`, "request_id", "c")
	want(t, a, obs.OK)
	text := a.Render()
	has(t, a, "creates fin_t (id INTEGER key, status TEXT)", "adds index fin_t_status ON fin_t (status)")
	if n := strings.Count(text, "(id INTEGER key, status TEXT)"); n != 1 {
		t.Fatalf("the shape is said %d times:\n%s", n, text)
	}
	if n := strings.Count(text, "who else reads fin_t"); n != 1 {
		t.Fatalf("who reads it is said %d times:\n%s", n, text)
	}
	seen := map[string]bool{}
	for _, c := range a.Next {
		if seen[c.String()] {
			t.Fatalf("next offers %s twice:\n%s", c, text)
		}
		seen[c.String()] = true
	}
}
