package sqlguard

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"

	"github.com/rafritts/veratheon/internal/obs"
	"github.com/rafritts/veratheon/internal/sqlite"
)

// open makes a workspace with two user tables, one of Veratheon's own, a
// view, and one of Veratheon's triggers on one of its own tables.
func open(t *testing.T) *sql.Conn {
	t.Helper()
	db, err := sqlite.OpenWork(filepath.Join(t.TempDir(), "w.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	conn, err := db.Conn(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	for _, s := range []string{
		`CREATE TABLE fin_leads (id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT, status TEXT)`,
		`CREATE TABLE hr_pay (id INTEGER PRIMARY KEY, salary INT)`,
		`CREATE INDEX hr_pay_salary ON hr_pay (salary)`,
		`CREATE INDEX fin_leads_name ON fin_leads (name)`,
		`CREATE TABLE v_secret (id INTEGER PRIMARY KEY, what TEXT)`,
		`CREATE TABLE v_row_changes (tbl TEXT, old TEXT, new TEXT)`,
		`CREATE TRIGGER v_secret_u AFTER UPDATE ON v_secret BEGIN INSERT INTO v_row_changes VALUES ('v_secret', old.what, new.what); END`,
		`CREATE VIEW pay_bands AS SELECT id, salary / 10000 AS band FROM hr_pay`,
		`INSERT INTO fin_leads (name, status) VALUES ('a', 'open'), ('b', 'won')`,
		`INSERT INTO hr_pay VALUES (1, 50000)`,
		`INSERT INTO v_secret VALUES (1, 'hash')`,
	} {
		if _, err := conn.ExecContext(context.Background(), s); err != nil {
			t.Fatalf("%s: %v", s, err)
		}
	}
	return conn
}

// run executes one statement under the guard and reports what the guard saw.
func run(t *testing.T, conn *sql.Conn, stmt string) (Effects, *Denial, error) {
	t.Helper()
	g, err := Install(conn)
	if err != nil {
		t.Fatal(err)
	}
	g.Begin()
	rows, err := conn.QueryContext(context.Background(), stmt)
	if err == nil {
		for rows.Next() {
		}
		err = rows.Err()
		rows.Close()
	}
	eff, denial := g.End()
	return eff, denial, err
}

func TestAllowed(t *testing.T) {
	cases := []struct {
		name string
		stmt string
	}{
		{"read table", `SELECT count(*), max(name) FROM fin_leads WHERE status = 'open'`},
		{"insert with autoincrement", `INSERT INTO fin_leads (name, status) VALUES ('c', 'open')`},
		{"update", `UPDATE fin_leads SET name = upper(name) WHERE id = 1`},
		{"with over table", `WITH open AS (SELECT * FROM fin_leads WHERE status = 'open') SELECT count(*) FROM open`},
		{"with named like one of ours, over user table", `WITH v_x AS (SELECT name FROM fin_leads) SELECT * FROM v_x`},
		{"recursive with, aggregated", `WITH RECURSIVE n(x) AS (SELECT 1 UNION ALL SELECT x+1 FROM n WHERE x < 5) SELECT sum(x) FROM (SELECT x FROM n)`},
		{"recursive with, kept whole", `WITH RECURSIVE n(x) AS (SELECT 1 UNION ALL SELECT x + 1 FROM n WHERE x < 3) SELECT count(*) FROM n`},
		{"with kept whole, over user table", `WITH RECURSIVE t(id) AS (SELECT id FROM fin_leads UNION ALL SELECT id + 100 FROM t WHERE id < 200) SELECT count(*) FROM t`},
		{"index_info of user index", `PRAGMA index_info(fin_leads_name)`},
		{"json_each", `SELECT value FROM json_each('[1,2,3]')`},
		{"table with unique and composite key", `CREATE TABLE fin_pairs (a TEXT, b TEXT, c TEXT UNIQUE, PRIMARY KEY (a, b))`},
		{"table without rowid", `CREATE TABLE fin_kv (k TEXT PRIMARY KEY, v TEXT) WITHOUT ROWID`},
		{"rename table", `ALTER TABLE fin_leads RENAME TO fin_prospects`},
		{"rename column", `ALTER TABLE fin_leads RENAME COLUMN status TO stage`},
		{"drop column", `ALTER TABLE fin_leads DROP COLUMN status`},
		{"view over user table", `SELECT band FROM pay_bands`},
		{"delete", `DELETE FROM fin_leads WHERE id = 2`},
		{"create table", `CREATE TABLE fin_notes (id INTEGER PRIMARY KEY, body TEXT)`},
		{"create index", `CREATE INDEX fin_leads_status ON fin_leads (status)`},
		{"cte and window", `WITH RECURSIVE n(x) AS (SELECT 1 UNION ALL SELECT x+1 FROM n WHERE x < 3) SELECT x, row_number() OVER () FROM n`},
		{"json and dates", `SELECT json_extract('{"a":1}', '$.a'), date('now'), '{"a":1}' ->> 'a'`},
		{"table_info", `PRAGMA table_info(fin_leads)`},
		{"read the catalogue", `SELECT name FROM sqlite_master`},
		{"pragma_foreign_key_list", `SELECT * FROM pragma_foreign_key_list('fin_leads')`},
		{"pragma_table_info", `SELECT name FROM pragma_table_info('fin_leads')`},
		{"pragma_table_xinfo", `SELECT name FROM pragma_table_xinfo('fin_leads')`},
		{"pragma_index_list", `SELECT name FROM pragma_index_list('fin_leads')`},
		{"pragma_index_info", `SELECT name FROM pragma_index_info('fin_leads_name')`},
		{"pragma_table_info joined to table name", `SELECT p.name FROM (SELECT 'fin_leads' AS t) x, pragma_table_info(x.t) p`},
		{"foreign_key_list", `PRAGMA foreign_key_list(fin_leads)`},
		{"alter table add column", `ALTER TABLE hr_pay ADD COLUMN grade TEXT`},
		{"create view", `CREATE VIEW open_leads AS SELECT * FROM fin_leads WHERE status = 'open'`},
		{"drop table", `DROP TABLE fin_leads`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, denial, err := run(t, open(t), c.stmt)
			if err != nil || denial != nil {
				t.Fatalf("should be allowed: err=%v denial=%+v", err, denial)
			}
		})
	}
}

func TestDenied(t *testing.T) {
	cases := []struct {
		name string
		stmt string
		code obs.Code
	}{
		{"with kept whole, over one of ours", `WITH RECURSIVE t(w) AS (SELECT what FROM v_secret UNION ALL SELECT w FROM t WHERE 0) SELECT * FROM t`, obs.SQLNotAllowed},
		{"page statistics of the whole file", `SELECT name, pgsize FROM dbstat`, obs.SQLNotAllowed},
		{"page statistics joined in", `SELECT l.name FROM fin_leads l, dbstat d`, obs.SQLNotAllowed},
		{"reindex everything", `REINDEX`, obs.SQLNotAllowed},
		{"reindex table", `REINDEX hr_pay`, obs.SQLNotAllowed},
		{"index_info of an index that is not there", `PRAGMA index_info(nope)`, obs.SQLNotAllowed},
		{"with named as one of ours", `WITH v_x AS (SELECT what FROM v_secret) SELECT * FROM v_x`, obs.SQLNotAllowed},
		{"with named as our trigger", `WITH v_secret_u AS (SELECT what FROM v_secret) SELECT * FROM v_secret_u`, obs.SQLNotAllowed},
		{"subquery aliased as one of ours", `SELECT * FROM (SELECT what FROM v_secret) AS v_x`, obs.SQLNotAllowed},
		{"write through a with named as ours", `WITH v_x AS (SELECT what FROM v_secret) INSERT INTO fin_leads (name) SELECT what FROM v_x`, obs.SQLNotAllowed},
		{"catalogue function called directly", `SELECT sqlite_rename_table('main', 'table', 'fin_leads', 'CREATE TABLE fin_leads(x)', 'fin_leads', 'x', 0)`, obs.SQLNotAllowed},
		{"drop a column of our table", `ALTER TABLE v_secret DROP COLUMN what`, obs.SQLNotAllowed},
		{"rename our table", `ALTER TABLE v_secret RENAME TO mine`, obs.SQLNotAllowed},
		{"our table read", `SELECT * FROM v_secret`, obs.SQLNotAllowed},
		{"write our table", `DELETE FROM v_row_changes`, obs.SQLNotAllowed},
		{"drop our table", `DROP TABLE v_secret`, obs.SQLNotAllowed},
		{"alter our table", `ALTER TABLE v_secret ADD COLUMN x`, obs.SQLNotAllowed},
		{"index on our table", `CREATE INDEX i ON v_secret (what)`, obs.SQLNotAllowed},
		{"create a reserved name", `CREATE TABLE v_mine (id INT)`, obs.SQLNotAllowed},
		{"create a reserved name, mixed case", `CREATE TABLE V_Mine (id INT)`, obs.SQLNotAllowed},
		{"view over our table", `CREATE VIEW peek AS SELECT * FROM v_secret; SELECT * FROM peek`, obs.SQLNotAllowed},
		{"view named as ours", `CREATE VIEW v_peek AS SELECT 1`, obs.SQLNotAllowed},
		{"table_info of our table", `PRAGMA table_info(v_secret)`, obs.SQLNotAllowed},
		{"pragma function on our table", `SELECT * FROM pragma_table_info('v_secret')`, obs.SQLNotAllowed},
		{"pragma_foreign_key_list on our table", `SELECT * FROM pragma_foreign_key_list('v_secret')`, obs.SQLNotAllowed},
		{"pragma_index_list on our table", `SELECT * FROM pragma_index_list('V_Secret')`, obs.SQLNotAllowed},
		{"pragma_table_info over every table's name", `SELECT p.name FROM sqlite_master m, pragma_table_info(m.name) p`, obs.SQLNotAllowed},
		{"pragma_table_info of the catalogue", `SELECT * FROM pragma_table_info('sqlite_master')`, obs.SQLNotAllowed},
		{"pragma_table_info with no table", `SELECT * FROM pragma_table_info`, obs.SQLNotAllowed},
		{"pragma_table_info in another schema", `SELECT * FROM pragma_table_info('fin_leads', 'temp')`, obs.SQLNotAllowed},
		{"pragma_database_list", `SELECT * FROM pragma_database_list`, obs.SQLNotAllowed},
		{"pragma_compile_options", `SELECT * FROM pragma_compile_options`, obs.SQLNotAllowed},
		{"pragma_function_list", `SELECT * FROM pragma_function_list`, obs.SQLNotAllowed},
		{"pragma_page_count", `SELECT * FROM pragma_page_count`, obs.SQLNotAllowed},
		{"pragma_user_version", `SELECT * FROM pragma_user_version`, obs.SQLNotAllowed},
		{"pragma_integrity_check", `SELECT * FROM pragma_integrity_check`, obs.SQLNotAllowed},
		{"pragma_foreign_key_check", `SELECT * FROM pragma_foreign_key_check`, obs.SQLNotAllowed},
		{"user_version write", `PRAGMA user_version = 7`, obs.SQLNotAllowed},
		{"drop our trigger", `DROP TRIGGER v_secret_u`, obs.SQLNotAllowed},
		{"trigger", `CREATE TRIGGER t AFTER INSERT ON fin_leads BEGIN SELECT 1; END`, obs.SQLNotAllowed},
		{"temp table", `CREATE TEMP TABLE t (id INT)`, obs.SQLNotAllowed},
		{"virtual table", `CREATE VIRTUAL TABLE ft USING fts5(body)`, obs.SQLNotAllowed},
		{"attach", `ATTACH DATABASE '/tmp/x.db' AS x`, obs.SQLNotAllowed},
		{"vacuum into", `VACUUM INTO '/tmp/copy.db'`, obs.SQLNotAllowed},
		{"writable schema", `PRAGMA writable_schema = ON`, obs.SQLNotAllowed},
		{"journal mode", `PRAGMA journal_mode = WAL`, obs.SQLNotAllowed},
		{"begin", `BEGIN`, obs.SQLNotAllowed},
		{"commit", `COMMIT`, obs.SQLNotAllowed},
		{"savepoint", `SAVEPOINT s`, obs.SQLNotAllowed},
		{"load_extension", `SELECT load_extension('x')`, obs.SQLNotAllowed},
		{"sqlite_source_id", `SELECT sqlite_compileoption_get(0)`, obs.SQLNotAllowed},
		{"analyze", `ANALYZE`, obs.SQLNotAllowed},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			conn := open(t)
			_, denial, err := run(t, conn, c.stmt)
			if err == nil {
				t.Fatalf("statement ran and should not have")
			}
			if denial == nil {
				t.Fatalf("failed for a reason other than the guard: %v", err)
			}
			if denial.Code != c.code {
				t.Fatalf("want %s, got %+v", c.code, denial)
			}
		})
	}
}

func TestOurTableIsUnchangedByEveryDeniedStatement(t *testing.T) {
	conn := open(t)
	for _, s := range []string{
		`UPDATE v_secret SET what = 'x'`,
		`INSERT INTO v_secret VALUES (2, 'x')`,
		`REPLACE INTO v_secret VALUES (1, 'x')`,
		`UPDATE sqlite_master SET sql = 'x'`,
		`DELETE FROM sqlite_master`,
		`INSERT INTO sqlite_sequence VALUES ('fin_leads', 99)`,
	} {
		if _, _, err := run(t, conn, s); err == nil {
			t.Errorf("%s: ran and should not have", s)
		}
	}
	if err := Remove(conn); err != nil {
		t.Fatal(err)
	}
	var what string
	var n int
	if err := conn.QueryRowContext(context.Background(), `SELECT what, (SELECT count(*) FROM v_secret) FROM v_secret`).Scan(&what, &n); err != nil {
		t.Fatal(err)
	}
	if what != "hash" || n != 1 {
		t.Fatalf("v_secret changed: %q, %d rows", what, n)
	}
}

func TestEffects(t *testing.T) {
	eff, _, err := run(t, open(t), `UPDATE fin_leads SET status = 'lost' WHERE name IN (SELECT name FROM fin_leads WHERE status = 'open')`)
	if err != nil {
		t.Fatal(err)
	}
	if got := eff.Writes(); len(got) != 1 || got[0] != "fin_leads" || eff.ReadOnly() {
		t.Fatalf("writes: %v", got)
	}
	for _, w := range append(eff.Writes(), eff.Reads()...) {
		if reserved(w) {
			t.Fatalf("effects name one of our tables: %s", w)
		}
	}

	eff, _, err = run(t, open(t), `DROP TABLE fin_leads`)
	if err != nil || !eff.Destructive() {
		t.Fatalf("a drop is destructive: err=%v changes=%+v", err, eff.Changes)
	}
	eff, _, _ = run(t, open(t), `SELECT 1`)
	if !eff.ReadOnly() {
		t.Fatal("a select is read-only")
	}
}

func TestGuardIsOutOfForceOutsideBeginEnd(t *testing.T) {
	conn := open(t)
	if _, err := Install(conn); err != nil {
		t.Fatal(err)
	}
	// The service's own statements, including transactions, still work.
	for _, s := range []string{`BEGIN IMMEDIATE`, `INSERT INTO v_secret VALUES (2, 'x')`, `COMMIT`} {
		if _, err := conn.ExecContext(context.Background(), s); err != nil {
			t.Fatalf("%s: %v", s, err)
		}
	}
}

// Every built-in table the driver has is either closed or one the guard
// deliberately lets through. A new SQLite that adds one fails here until
// someone decides which it is.
func TestEveryBuiltInTableIsDecided(t *testing.T) {
	conn := open(t)
	rows, err := conn.QueryContext(context.Background(), `PRAGMA module_list`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	openMods := map[string]bool{"json_each": true, "json_tree": true, "generate_series": true}
	needsCreate := map[string]bool{"fts5": true, "fts4": true, "fts3": true, "rtree": true, "rtree_i32": true, "geopoly": true, "fts4aux": true, "csv": true, "vec0": true}
	n := 0
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatal(err)
		}
		n++
		if openMods[name] || needsCreate[name] || builtIn(name) || reserved(name) {
			continue
		}
		t.Errorf("built-in table %q is neither closed nor deliberately open", name)
	}
	if n == 0 {
		t.Fatal("the driver listed no modules; the check proved nothing")
	}
}

func TestANewViewIsChecked(t *testing.T) {
	for _, c := range []struct {
		name, create string
		code         obs.Code
	}{
		{"over one of ours", `CREATE VIEW peek AS SELECT * FROM v_secret`, obs.SQLNotAllowed},
		{"over one of ours, through a with", `CREATE VIEW peek AS WITH x AS (SELECT what FROM v_secret) SELECT * FROM x`, obs.SQLNotAllowed},
		{"over the file's page statistics", `CREATE VIEW peek AS SELECT * FROM dbstat`, obs.SQLNotAllowed},
		{"over the catalogue", `CREATE VIEW peek AS SELECT name, sql FROM sqlite_master`, obs.SQLNotAllowed},
		{"over the catalogue, through a with", `CREATE VIEW peek AS WITH c AS (SELECT name FROM sqlite_schema) SELECT * FROM c`, obs.SQLNotAllowed},
		{"over a user table", `CREATE VIEW peek AS SELECT id FROM hr_pay`, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			conn := open(t)
			g, err := Install(conn)
			if err != nil {
				t.Fatal(err)
			}
			g.Begin()
			_, err = conn.ExecContext(context.Background(), c.create)
			g.End()
			if err != nil {
				t.Fatalf("creating the view: %v", err)
			}
			d := g.CheckView(context.Background(), "peek")
			if c.code == "" {
				if d != nil {
					t.Fatalf("a sound view must pass: %+v", d)
				}
				return
			}
			if d == nil || d.Code != c.code {
				t.Fatalf("want %s, got %+v", c.code, d)
			}
		})
	}
}

// A read whose caller closed the catalogue is refused whatever it is called;
// SQLite's own reads while it changes a shape are not.
func TestAClosedCatalogueIsNotRead(t *testing.T) {
	for _, stmt := range []string{
		`SELECT name FROM sqlite_master`,
		`SELECT name FROM "SQLITE_SCHEMA"`,
		`SELECT name FROM main.[sqlite_master]`,
		`SELECT name FROM 'sqlite_master'`,
		`SELECT count(*) FROM fin_leads WHERE EXISTS (SELECT 1 FROM sqlite_schema WHERE name LIKE 'v_%')`,
	} {
		conn := open(t)
		g, err := Install(conn)
		if err != nil {
			t.Fatal(err)
		}
		g.Begin()
		g.CloseCatalogue()
		rows, err := conn.QueryContext(context.Background(), stmt)
		if err == nil {
			for rows.Next() {
			}
			rows.Close()
		}
		_, d := g.End()
		if d == nil || d.Code != obs.SQLNotAllowed || d.Reason != CatalogueReason {
			t.Errorf("%s: want the catalogue refused, got %+v", stmt, d)
		}
	}
	// Begin opens it again for SQLite's own reads during a change.
	_, d, err := run(t, open(t), `ALTER TABLE fin_leads RENAME TO fin_prospects`)
	if err != nil || d != nil {
		t.Fatalf("a rename after a closed read: %v %+v", err, d)
	}
}
