package sqlguard

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/sqlite"
)

// fake is a caller with explicit Grants. A librarian is allowed everything.
type fake struct {
	read, write, manage map[string]bool
	createPrefix        string
	librarian           bool
}

func (f fake) CanRead(t string) bool   { return f.librarian || f.read[t] || f.write[t] || f.manage[t] }
func (f fake) CanWrite(t string) bool  { return f.librarian || f.write[t] || f.manage[t] }
func (f fake) CanManage(t string) bool { return f.librarian || f.manage[t] }
func (f fake) CanCreate(t string) bool {
	return f.librarian || (f.createPrefix != "" && len(t) >= len(f.createPrefix) && t[:len(f.createPrefix)] == f.createPrefix)
}
func (f fake) CanMakeViews() bool { return f.librarian }

func names(n ...string) map[string]bool { return set(n...) }

// open makes a workspace with two bot tables, one of Veratheon's own, a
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

// run executes one statement as the caller and reports what the guard saw.
func run(t *testing.T, conn *sql.Conn, who Access, stmt string) (Effects, *Denial, error) {
	t.Helper()
	g, err := Install(conn, who)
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

var finBot = fake{read: names("fin_leads"), write: names("fin_leads"), createPrefix: "fin_"}

func TestAllowed(t *testing.T) {
	cases := []struct {
		name string
		who  Access
		stmt string
	}{
		{"read own table", finBot, `SELECT count(*), max(name) FROM fin_leads WHERE status = 'open'`},
		{"insert with autoincrement", finBot, `INSERT INTO fin_leads (name, status) VALUES ('c', 'open')`},
		{"update", finBot, `UPDATE fin_leads SET name = upper(name) WHERE id = 1`},
		{"with over own table", finBot, `WITH open AS (SELECT * FROM fin_leads WHERE status = 'open') SELECT count(*) FROM open`},
		{"with named like one of ours, over own table", finBot, `WITH v_x AS (SELECT name FROM fin_leads) SELECT * FROM v_x`},
		{"recursive with, aggregated", finBot, `WITH RECURSIVE n(x) AS (SELECT 1 UNION ALL SELECT x+1 FROM n WHERE x < 5) SELECT sum(x) FROM (SELECT x FROM n)`},
		{"recursive with, kept whole", finBot, `WITH RECURSIVE n(x) AS (SELECT 1 UNION ALL SELECT x + 1 FROM n WHERE x < 3) SELECT count(*) FROM n`},
		{"with kept whole, over own table", finBot, `WITH RECURSIVE t(id) AS (SELECT id FROM fin_leads UNION ALL SELECT id + 100 FROM t WHERE id < 200) SELECT count(*) FROM t`},
		{"index_info of own index", finBot, `PRAGMA index_info(fin_leads_name)`},
		{"json_each", finBot, `SELECT value FROM json_each('[1,2,3]')`},
		{"table with unique and composite key", finBot, `CREATE TABLE fin_pairs (a TEXT, b TEXT, c TEXT UNIQUE, PRIMARY KEY (a, b))`},
		{"table without rowid", finBot, `CREATE TABLE fin_kv (k TEXT PRIMARY KEY, v TEXT) WITHOUT ROWID`},
		{"custodian renames the table", fake{manage: names("fin_leads"), createPrefix: "fin_"}, `ALTER TABLE fin_leads RENAME TO fin_prospects`},
		{"custodian renames a column", fake{manage: names("fin_leads")}, `ALTER TABLE fin_leads RENAME COLUMN status TO stage`},
		{"custodian drops a column", fake{manage: names("fin_leads")}, `ALTER TABLE fin_leads DROP COLUMN status`},
		{"view, with Grants on what is beneath it", fake{read: names("pay_bands", "hr_pay")}, `SELECT band FROM pay_bands`},
		{"delete", finBot, `DELETE FROM fin_leads WHERE id = 2`},
		{"create under own prefix", finBot, `CREATE TABLE fin_notes (id INTEGER PRIMARY KEY, body TEXT)`},
		{"index under own prefix", finBot, `CREATE INDEX fin_leads_status ON fin_leads (status)`},
		{"cte and window", finBot, `WITH RECURSIVE n(x) AS (SELECT 1 UNION ALL SELECT x+1 FROM n WHERE x < 3) SELECT x, row_number() OVER () FROM n`},
		{"json and dates", finBot, `SELECT json_extract('{"a":1}', '$.a'), date('now'), '{"a":1}' ->> 'a'`},
		{"table_info of a readable table", finBot, `PRAGMA table_info(fin_leads)`},
		{"read the catalogue", finBot, `SELECT name FROM sqlite_master`},
		{"pragma_foreign_key_list of a readable table", finBot, `SELECT * FROM pragma_foreign_key_list('fin_leads')`},
		{"pragma_table_info of a readable table", finBot, `SELECT name FROM pragma_table_info('fin_leads')`},
		{"pragma_table_xinfo of a readable table", finBot, `SELECT name FROM pragma_table_xinfo('fin_leads')`},
		{"pragma_index_list of a readable table", finBot, `SELECT name FROM pragma_index_list('fin_leads')`},
		{"pragma_index_info of an index of a readable table", finBot, `SELECT name FROM pragma_index_info('fin_leads_name')`},
		{"pragma_table_info joined to a readable table's name", finBot, `SELECT p.name FROM (SELECT 'fin_leads' AS t) x, pragma_table_info(x.t) p`},
		{"foreign_key_list of a readable table", finBot, `PRAGMA foreign_key_list(fin_leads)`},
		{"librarian alters", fake{librarian: true}, `ALTER TABLE hr_pay ADD COLUMN grade TEXT`},
		{"librarian makes a view", fake{librarian: true}, `CREATE VIEW open_leads AS SELECT * FROM fin_leads WHERE status = 'open'`},
		{"custodian drops", fake{manage: names("fin_leads")}, `DROP TABLE fin_leads`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, denial, err := run(t, open(t), c.who, c.stmt)
			if err != nil || denial != nil {
				t.Fatalf("should be allowed: err=%v denial=%+v", err, denial)
			}
		})
	}
}

func TestDenied(t *testing.T) {
	lib := fake{librarian: true}
	cases := []struct {
		name string
		who  Access
		stmt string
		code obs.Code
	}{
		{"read without a Grant", finBot, `SELECT * FROM hr_pay`, obs.NoReadGrant},
		{"read through a join", finBot, `SELECT l.name FROM fin_leads l JOIN hr_pay p ON p.id = l.id`, obs.NoReadGrant},
		{"read through a subquery", finBot, `SELECT name FROM fin_leads WHERE id IN (SELECT id FROM hr_pay)`, obs.NoReadGrant},
		{"count without a Grant", finBot, `SELECT count(*) FROM hr_pay`, obs.NoReadGrant},
		{"table behind a view, no Grant at all", finBot, `SELECT * FROM pay_bands`, obs.NoReadGrant},
		{"table behind a view, Grant on the view only", fake{read: names("pay_bands")}, `SELECT * FROM pay_bands`, obs.NoReadGrant},
		{"with named after a readable table", finBot, `WITH fin_leads AS (SELECT * FROM hr_pay) SELECT * FROM fin_leads`, obs.NoReadGrant},
		{"with named after a readable view", fake{read: names("pay_bands")}, `WITH pay_bands AS (SELECT * FROM hr_pay) SELECT * FROM pay_bands`, obs.NoReadGrant},
		{"nested with named after a readable table", finBot, `SELECT * FROM (WITH fin_leads AS (SELECT salary FROM hr_pay) SELECT * FROM fin_leads)`, obs.NoReadGrant},
		{"with kept whole, over a table not readable", finBot, `WITH RECURSIVE t(id) AS (SELECT id FROM hr_pay UNION ALL SELECT id + 100 FROM t WHERE id < 200) SELECT count(*) FROM t`, obs.NoReadGrant},
		{"with kept whole, over one of ours", finBot, `WITH RECURSIVE t(w) AS (SELECT what FROM v_secret UNION ALL SELECT w FROM t WHERE 0) SELECT * FROM t`, obs.SQLNotAllowed},
		{"with kept whole, named after a table not readable", finBot, `WITH RECURSIVE hr_pay(id) AS (SELECT 1 UNION ALL SELECT id + 1 FROM hr_pay WHERE id < 3) SELECT salary FROM main.hr_pay`, obs.NoReadGrant},
		{"page statistics of the whole file", fake{librarian: true}, `SELECT name, pgsize FROM dbstat`, obs.SQLNotAllowed},
		{"page statistics joined in", finBot, `SELECT l.name FROM fin_leads l, dbstat d`, obs.SQLNotAllowed},
		{"reindex everything", fake{librarian: true}, `REINDEX`, obs.SQLNotAllowed},
		{"reindex another's table", finBot, `REINDEX hr_pay`, obs.SQLNotAllowed},
		{"index_info of another's index", finBot, `PRAGMA index_info(hr_pay_salary)`, obs.NoReadGrant},
		{"index_info of an index that is not there", finBot, `PRAGMA index_info(nope)`, obs.SQLNotAllowed},
		{"with named as one of ours", finBot, `WITH v_x AS (SELECT what FROM v_secret) SELECT * FROM v_x`, obs.SQLNotAllowed},
		{"with named as our trigger", finBot, `WITH v_secret_u AS (SELECT what FROM v_secret) SELECT * FROM v_secret_u`, obs.SQLNotAllowed},
		{"with named as one of ours, librarian", fake{librarian: true}, `WITH v_x AS (SELECT what FROM v_secret) SELECT * FROM v_x`, obs.SQLNotAllowed},
		{"subquery aliased as one of ours", finBot, `SELECT * FROM (SELECT what FROM v_secret) AS v_x`, obs.SQLNotAllowed},
		{"write through a with named as ours", finBot, `WITH v_x AS (SELECT what FROM v_secret) INSERT INTO fin_leads (name) SELECT what FROM v_x`, obs.SQLNotAllowed},
		{"catalogue function called directly", fake{librarian: true}, `SELECT sqlite_rename_table('main', 'table', 'fin_leads', 'CREATE TABLE fin_leads(x)', 'fin_leads', 'x', 0)`, obs.SQLNotAllowed},
		{"drop a column of our table", fake{librarian: true}, `ALTER TABLE v_secret DROP COLUMN what`, obs.SQLNotAllowed},
		{"rename our table", fake{librarian: true}, `ALTER TABLE v_secret RENAME TO mine`, obs.SQLNotAllowed},
		{"write with read only", fake{read: names("fin_leads")}, `UPDATE fin_leads SET name = 'x'`, obs.NoWriteGrant},
		{"insert from a table not readable", finBot, `INSERT INTO fin_leads (name) SELECT salary FROM hr_pay`, obs.NoReadGrant},
		{"create outside own prefix", finBot, `CREATE TABLE hr_x (id INT)`, obs.NoWriteGrant},
		{"alter without manage", finBot, `ALTER TABLE fin_leads ADD COLUMN x TEXT`, obs.NoManageGrant},
		{"drop without manage", finBot, `DROP TABLE fin_leads`, obs.NoManageGrant},
		{"rename without manage", finBot, `ALTER TABLE fin_leads RENAME TO fin_old`, obs.NoManageGrant},
		{"view by a working bot", finBot, `CREATE VIEW fin_v AS SELECT * FROM fin_leads`, obs.RankRequired},

		{"our table, working bot", finBot, `SELECT * FROM v_secret`, obs.SQLNotAllowed},
		{"our table, librarian", lib, `SELECT * FROM v_secret`, obs.SQLNotAllowed},
		{"write our table, librarian", lib, `DELETE FROM v_row_changes`, obs.SQLNotAllowed},
		{"drop our table, librarian", lib, `DROP TABLE v_secret`, obs.SQLNotAllowed},
		{"alter our table, librarian", lib, `ALTER TABLE v_secret ADD COLUMN x`, obs.SQLNotAllowed},
		{"index on our table", lib, `CREATE INDEX i ON v_secret (what)`, obs.SQLNotAllowed},
		{"create a reserved name", lib, `CREATE TABLE v_mine (id INT)`, obs.SQLNotAllowed},
		{"create a reserved name, mixed case", lib, `CREATE TABLE V_Mine (id INT)`, obs.SQLNotAllowed},
		{"view over our table", lib, `CREATE VIEW peek AS SELECT * FROM v_secret; SELECT * FROM peek`, obs.SQLNotAllowed},
		{"view named as ours", lib, `CREATE VIEW v_peek AS SELECT 1`, obs.SQLNotAllowed},
		{"table_info of our table", lib, `PRAGMA table_info(v_secret)`, obs.SQLNotAllowed},
		{"pragma function on our table", lib, `SELECT * FROM pragma_table_info('v_secret')`, obs.SQLNotAllowed},
		{"pragma_foreign_key_list on our table", lib, `SELECT * FROM pragma_foreign_key_list('v_secret')`, obs.SQLNotAllowed},
		{"pragma_index_list on our table", lib, `SELECT * FROM pragma_index_list('V_Secret')`, obs.SQLNotAllowed},
		{"pragma_table_info of a table not readable", finBot, `SELECT * FROM pragma_table_info('hr_pay')`, obs.NoReadGrant},
		{"pragma_foreign_key_list of a table not readable", finBot, `SELECT * FROM pragma_foreign_key_list('hr_pay')`, obs.NoReadGrant},
		{"pragma_index_info of another's index", finBot, `SELECT * FROM pragma_index_info('hr_pay_salary')`, obs.NoReadGrant},
		{"pragma_table_info over every table's name", finBot, `SELECT p.name FROM sqlite_master m, pragma_table_info(m.name) p`, obs.SQLNotAllowed},
		{"pragma_table_info over bot tables' names", finBot, `SELECT p.name FROM sqlite_master m, pragma_table_info(m.name) p WHERE m.name NOT LIKE 'v\_%' ESCAPE '\' AND m.name NOT LIKE 'sqlite%' AND m.type = 'table'`, obs.NoReadGrant},
		{"pragma_table_info of the catalogue", lib, `SELECT * FROM pragma_table_info('sqlite_master')`, obs.SQLNotAllowed},
		{"pragma_table_info with no table", lib, `SELECT * FROM pragma_table_info`, obs.SQLNotAllowed},
		{"pragma_table_info in another schema", lib, `SELECT * FROM pragma_table_info('fin_leads', 'temp')`, obs.SQLNotAllowed},
		{"pragma_database_list", lib, `SELECT * FROM pragma_database_list`, obs.SQLNotAllowed},
		{"pragma_compile_options", lib, `SELECT * FROM pragma_compile_options`, obs.SQLNotAllowed},
		{"pragma_function_list", lib, `SELECT * FROM pragma_function_list`, obs.SQLNotAllowed},
		{"pragma_page_count", lib, `SELECT * FROM pragma_page_count`, obs.SQLNotAllowed},
		{"pragma_user_version", lib, `SELECT * FROM pragma_user_version`, obs.SQLNotAllowed},
		{"pragma_integrity_check", lib, `SELECT * FROM pragma_integrity_check`, obs.SQLNotAllowed},
		{"pragma_foreign_key_check", lib, `SELECT * FROM pragma_foreign_key_check`, obs.SQLNotAllowed},
		{"user_version write", lib, `PRAGMA user_version = 7`, obs.SQLNotAllowed},
		{"drop our trigger", lib, `DROP TRIGGER v_secret_u`, obs.SQLNotAllowed},

		{"trigger", lib, `CREATE TRIGGER t AFTER INSERT ON fin_leads BEGIN SELECT 1; END`, obs.SQLNotAllowed},
		{"temp table", lib, `CREATE TEMP TABLE t (id INT)`, obs.SQLNotAllowed},
		{"virtual table", lib, `CREATE VIRTUAL TABLE ft USING fts5(body)`, obs.SQLNotAllowed},
		{"attach", lib, `ATTACH DATABASE '/tmp/x.db' AS x`, obs.SQLNotAllowed},
		{"vacuum into", lib, `VACUUM INTO '/tmp/copy.db'`, obs.SQLNotAllowed},
		{"writable schema", lib, `PRAGMA writable_schema = ON`, obs.SQLNotAllowed},
		{"journal mode", lib, `PRAGMA journal_mode = WAL`, obs.SQLNotAllowed},
		{"begin", lib, `BEGIN`, obs.SQLNotAllowed},
		{"commit", lib, `COMMIT`, obs.SQLNotAllowed},
		{"savepoint", lib, `SAVEPOINT s`, obs.SQLNotAllowed},
		{"load_extension", lib, `SELECT load_extension('x')`, obs.SQLNotAllowed},
		{"sqlite_source_id", lib, `SELECT sqlite_compileoption_get(0)`, obs.SQLNotAllowed},
		{"analyze", lib, `ANALYZE`, obs.SQLNotAllowed},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			conn := open(t)
			_, denial, err := run(t, conn, c.who, c.stmt)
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
	lib := fake{librarian: true}
	for _, s := range []string{
		`UPDATE v_secret SET what = 'x'`,
		`INSERT INTO v_secret VALUES (2, 'x')`,
		`REPLACE INTO v_secret VALUES (1, 'x')`,
		`UPDATE sqlite_master SET sql = 'x'`,
		`DELETE FROM sqlite_master`,
		`INSERT INTO sqlite_sequence VALUES ('fin_leads', 99)`,
	} {
		if _, _, err := run(t, conn, lib, s); err == nil {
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
	eff, _, err := run(t, open(t), finBot, `UPDATE fin_leads SET status = 'lost' WHERE name IN (SELECT name FROM fin_leads WHERE status = 'open')`)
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

	eff, _, err = run(t, open(t), fake{manage: names("fin_leads")}, `DROP TABLE fin_leads`)
	if err != nil || !eff.Destructive() {
		t.Fatalf("a drop is destructive: err=%v changes=%+v", err, eff.Changes)
	}
	eff, _, _ = run(t, open(t), finBot, `SELECT 1`)
	if !eff.ReadOnly() {
		t.Fatal("a select is read-only")
	}
}

func TestGuardIsOutOfForceOutsideBeginEnd(t *testing.T) {
	conn := open(t)
	if _, err := Install(conn, fake{}); err != nil {
		t.Fatal(err)
	}
	// The service's own statements, including transactions, still work.
	for _, s := range []string{`BEGIN IMMEDIATE`, `INSERT INTO v_secret VALUES (2, 'x')`, `COMMIT`} {
		if _, err := conn.ExecContext(context.Background(), s); err != nil {
			t.Fatalf("%s: %v", s, err)
		}
	}
}

// Every built-in table the driver has is either closed to bots or one the
// guard deliberately lets through. A new SQLite that adds one fails here
// until someone decides which it is.
func TestEveryBuiltInTableIsDecided(t *testing.T) {
	conn := open(t)
	rows, err := conn.QueryContext(context.Background(), `PRAGMA module_list`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	open := map[string]bool{"json_each": true, "json_tree": true, "generate_series": true}
	// Modules that only work once a table is created from them, which a
	// bot cannot do, or that the pragma_ prefix already closes.
	needsCreate := map[string]bool{"fts5": true, "fts4": true, "fts3": true, "rtree": true, "rtree_i32": true, "geopoly": true, "fts4aux": true, "csv": true, "vec0": true}
	n := 0
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatal(err)
		}
		n++
		if open[name] || needsCreate[name] || builtIn(name) || reserved(name) {
			continue
		}
		t.Errorf("built-in table %q is neither closed nor deliberately open", name)
	}
	if n == 0 {
		t.Fatal("the driver listed no modules; the check proved nothing")
	}
}

func TestANewViewIsCheckedAsItsMaker(t *testing.T) {
	lib := fake{librarian: true}
	for _, c := range []struct {
		name, create string
		who          Access
		code         obs.Code
	}{
		{"over one of ours", `CREATE VIEW peek AS SELECT * FROM v_secret`, lib, obs.SQLNotAllowed},
		{"over one of ours, through a with", `CREATE VIEW peek AS WITH x AS (SELECT what FROM v_secret) SELECT * FROM x`, lib, obs.SQLNotAllowed},
		{"over the file's page statistics", `CREATE VIEW peek AS SELECT * FROM dbstat`, lib, obs.SQLNotAllowed},
		{"over the catalogue", `CREATE VIEW peek AS SELECT name, sql FROM sqlite_master`, lib, obs.SQLNotAllowed},
		{"over the catalogue, through a with", `CREATE VIEW peek AS WITH c AS (SELECT name FROM sqlite_schema) SELECT * FROM c`, lib, obs.SQLNotAllowed},
		{"over a readable table", `CREATE VIEW peek AS SELECT id FROM hr_pay`, lib, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			conn := open(t)
			g, err := Install(conn, c.who)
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

// The catalogue named every table, Veratheon's and those of
// areas the caller holds nothing on. A read whose caller closed it is
// refused whatever it is called; SQLite's own reads while it changes a
// shape are not.
func TestAClosedCatalogueIsNotRead(t *testing.T) {
	for _, stmt := range []string{
		`SELECT name FROM sqlite_master`,
		`SELECT name FROM "SQLITE_SCHEMA"`,
		`SELECT name FROM main.[sqlite_master]`,
		`SELECT name FROM 'sqlite_master'`,
		`SELECT count(*) FROM fin_leads WHERE EXISTS (SELECT 1 FROM sqlite_schema WHERE name LIKE 'v_%')`,
	} {
		conn := open(t)
		g, err := Install(conn, finBot)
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
	_, d, err := run(t, open(t), fake{manage: names("fin_leads"), createPrefix: "fin_"}, `ALTER TABLE fin_leads RENAME TO fin_prospects`)
	if err != nil || d != nil {
		t.Fatalf("a rename after a closed read: %v %+v", err, d)
	}
}
