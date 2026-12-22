package record

import (
	"strings"
	"testing"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
)

func TestKeysAndUniqueConstraints(t *testing.T) {
	e := newEnv(t)
	for i, q := range []string{
		`CREATE TABLE fin_people (id INTEGER PRIMARY KEY, email TEXT UNIQUE)`,
		`CREATE TABLE fin_totals (region TEXT, year INT, total REAL, PRIMARY KEY (region, year))`,
		`CREATE TABLE fin_codes (code TEXT PRIMARY KEY, label TEXT) WITHOUT ROWID`,
	} {
		want(t, e.sql(e.fin, q, "request_id", "c"+itoa(i)), obs.OK)
	}
	if n := e.one(`SELECT count(*) FROM v_tables WHERE name IN ('fin_people', 'fin_totals', 'fin_codes') AND created_by = 'p_finance-bot'`); n != 3 {
		t.Fatalf("%d of 3 tables registered", n)
	}
	want(t, e.sql(e.fin, `INSERT INTO fin_people (email) VALUES ('a@x')`, "request_id", "i1"), obs.OK)
	a := e.sql(e.fin, `INSERT INTO fin_people (email) VALUES ('a@x')`, "request_id", "i2")
	want(t, a, obs.BadRequest)
	has(t, a, "UNIQUE constraint failed")
}

func TestRenameCarriesTheTableAlong(t *testing.T) {
	e := newEnv(t)
	leads(e, 3)
	e.setup(`INSERT INTO v_grants (principal_id, level, on_kind, target, made_at) VALUES ('p_sales-bot', 'read', 'table', 'fin_leads', '` + store.FormatTime(start) + `')`)
	want(t, e.sql(e.fin, `UPDATE fin_leads SET status = 'x' WHERE id = 1`, "request_id", "u"), obs.OK)

	a := e.sql(e.fin, `ALTER TABLE fin_leads RENAME TO fin_prospects`, "request_id", "r")
	want(t, a, obs.OK)
	has(t, a, "renames fin_leads to fin_prospects", "where:      area finance · custodian you")
	for q, want := range map[string]int64{
		`SELECT count(*) FROM v_tables WHERE name = 'fin_prospects'`:                                                               1,
		`SELECT count(*) FROM v_tables WHERE name = 'fin_leads'`:                                                                   0,
		`SELECT count(*) FROM v_custody WHERE target = 'fin_prospects' AND custodian = 'p_finance-bot'`:                            1,
		`SELECT count(*) FROM v_grants WHERE on_kind = 'table' AND target = 'fin_prospects' AND principal_id = 'p_sales-bot'`:      1,
		`SELECT count(*) FROM v_row_changes WHERE tbl = 'fin_prospects'`:                                                           1,
		`SELECT count(*) FROM v_row_changes WHERE tbl = 'fin_leads'`:                                                               0,
		`SELECT count(*) FROM v_schema_changes WHERE kind = 'rename_table' AND tbl = 'fin_leads' AND renamed_to = 'fin_prospects'`: 1,
		`SELECT count(*) FROM v_schema_changes WHERE kind = 'create_table' AND tbl = 'fin_prospects'`:                              1,
	} {
		if got := e.one(q); got != want {
			t.Errorf("%s: %d, want %d", q, got, want)
		}
	}
	// sales-bot still reads it under the new name.
	want(t, e.sql(e.sales, `SELECT count(*) FROM fin_prospects`), obs.OK)
	s := e.do(e.a, e.fin, "status", verb.Args{"table": "fin_prospects"})
	has(t, s, "last change of shape: rename table by you")

	// A name the caller could not create, or a reserved one, is refused,
	// though the authorizer never sees it.
	a = e.sql(e.fin, `ALTER TABLE fin_prospects RENAME TO hr_prospects`, "request_id", "r2")
	want(t, a, obs.NoWriteGrant)
	has(t, a, "a name you could not create")
	a = e.sql(e.fin, `ALTER TABLE fin_prospects RENAME TO v_prospects`, "request_id", "r3")
	want(t, a, obs.SQLNotAllowed)
	if n := e.one(`SELECT count(*) FROM sqlite_schema WHERE name = 'fin_prospects'`); n != 1 {
		t.Fatal("a refused rename was applied")
	}
}

func TestRenameAndDropAColumn(t *testing.T) {
	e := newEnv(t)
	leads(e, 3)
	a := e.sql(e.fin, `ALTER TABLE fin_leads RENAME COLUMN status TO stage`, "request_id", "rc")
	want(t, a, obs.OK)
	has(t, a, "alter table fin_leads: now (id INTEGER key, name TEXT, stage TEXT)")
	if n := e.one(`SELECT count(*) FROM v_schema_changes WHERE request_id = 'rc' AND kind = 'alter_table' AND shape_after LIKE '%stage%' AND marked_copy = 0`); n != 1 {
		t.Fatal("the column rename is not recorded")
	}

	a = e.sql(e.fin, `ALTER TABLE fin_leads DROP COLUMN stage`, "request_id", "dc")
	want(t, a, obs.NeedsConfirm)
	has(t, a, "it drops a column of fin_leads", "a copy of the whole workspace would be kept first")
	if n := e.one(`SELECT count(*) FROM pragma_table_info('fin_leads')`); n != 3 {
		t.Fatal("the preview dropped the column")
	}
	marked := e.marked()
	b := e.sql(e.fin, `ALTER TABLE fin_leads DROP COLUMN stage`, "request_id", "dc2", "confirm", codeOf(t, a))
	want(t, b, obs.OK)
	golden(t, "drop_column", b)
	if got := e.marked(); got != marked+1 {
		t.Fatalf("marked copies %d, want %d", got, marked+1)
	}
	if n := e.one(`SELECT count(*) FROM v_schema_changes WHERE request_id = 'dc2' AND kind = 'alter_table' AND marked_copy = 1 AND shape_before LIKE '%stage%' AND shape_after NOT LIKE '%stage%'`); n != 1 {
		t.Fatal("the column drop is not recorded with both shapes and its marked copy")
	}
}

// A table's foreign keys are shown wherever its shape is: describe and
// the create receipt once listed columns only, so a bot had to guess at
// keys that were stored and enforced.
func TestShapeShowsForeignKeys(t *testing.T) {
	e := newEnv(t)
	want(t, e.sql(e.fin, `CREATE TABLE fin_accounts (id INTEGER PRIMARY KEY, region TEXT, code TEXT, UNIQUE (region, code))`, "request_id", "a"), obs.OK)
	create := `CREATE TABLE fin_leads (id INTEGER PRIMARY KEY, account INTEGER REFERENCES fin_accounts(id) ON DELETE CASCADE, region TEXT, code TEXT, FOREIGN KEY (region, code) REFERENCES fin_accounts(region, code))`
	a := e.sql(e.fin, create, "dry_run", true)
	want(t, a, obs.OK)
	has(t, a, "account INTEGER references fin_accounts(id) on delete cascade", "key (region, code) references fin_accounts(region, code)")
	a = e.sql(e.fin, create, "request_id", "l")
	want(t, a, obs.OK)
	has(t, a, "creates fin_leads (id INTEGER key, account INTEGER references fin_accounts(id) on delete cascade, region TEXT, code TEXT, key (region, code) references fin_accounts(region, code))",
		"creates fin_leads (id INTEGER key, account INTEGER references fin_accounts(id) on delete cascade")
	a = e.do(e.a, e.fin, "describe", verb.Args{"table": "fin_leads"})
	want(t, a, obs.OK)
	has(t, a, "  account INTEGER references fin_accounts(id) on delete cascade\n", "  key (region, code) references fin_accounts(region, code)\n")
}

// The table-valued shape pragmas work on a table the caller can read; on
// Veratheon's own tables they are refused, and a pragma is never called a
// table: pragma_foreign_key_list('t') was once refused as "a table SQL
// cannot reach" while sqlite_master was allowed.
func TestShapePragmasAsTables(t *testing.T) {
	e := newEnv(t)
	want(t, e.sql(e.fin, `CREATE TABLE fin_accounts (id INTEGER PRIMARY KEY)`, "request_id", "a"), obs.OK)
	want(t, e.sql(e.fin, `CREATE TABLE fin_leads (id INTEGER PRIMARY KEY, account INTEGER REFERENCES fin_accounts(id))`, "request_id", "l"), obs.OK)
	a := e.sql(e.fin, `SELECT "table", "from", "to" FROM pragma_foreign_key_list('fin_leads')`)
	want(t, a, obs.OK)
	has(t, a, "table: fin_accounts", "from: account", "to: id")
	a = e.sql(e.fin, `SELECT name FROM pragma_table_info('v_principals')`)
	want(t, a, obs.SQLNotAllowed)
	has(t, a, "it describes a table SQL cannot reach (pragma table_info(v_principals))", "Veratheon's own tables are reached only through its verbs")
	a = e.sql(e.fin, `SELECT * FROM pragma_database_list`)
	want(t, a, obs.SQLNotAllowed)
	has(t, a, "this pragma is not available")
	if strings.Contains(a.Render(), "table SQL cannot reach") || strings.Contains(a.Render(), "this table") {
		t.Fatalf("a pragma was called a table:\n%s", a.Render())
	}
}

// A foreign-key failure names the value with no row, and not a change of
// shape that cannot explain it; a name that no longer fits still says who
// changed the shape. A bare "FOREIGN KEY constraint failed" beside "the
// shape changed a minute ago" left a bot hunting for the bad value.
func TestForeignKeyFailureNamesTheKeys(t *testing.T) {
	e := newEnv(t)
	want(t, e.sql(e.fin, `CREATE TABLE fin_accounts (id INTEGER PRIMARY KEY)`, "request_id", "a"), obs.OK)
	want(t, e.sql(e.fin, `CREATE TABLE fin_leads (id INTEGER PRIMARY KEY, account INTEGER REFERENCES fin_accounts(id))`, "request_id", "l"), obs.OK)
	a := e.sql(e.fin, `INSERT INTO fin_leads (account) VALUES (99)`, "request_id", "i")
	want(t, a, obs.BadRequest)
	has(t, a, "FOREIGN KEY constraint failed", "fin_leads.account values with no row in fin_accounts: 99")
	if strings.Contains(a.Render(), "changed the shape") {
		t.Fatalf("a foreign-key failure blamed a change of shape:\n%s", a.Render())
	}
	a = e.sql(e.fin, `SELECT nope FROM fin_leads`)
	want(t, a, obs.BadRequest)
	has(t, a, "changed the shape of fin_leads")
}

// After a join, next: offers no generic describe of each table, which only
// cost a bot tokens; after a read of one table it does.
func TestNextAfterAJoin(t *testing.T) {
	e := newEnv(t)
	want(t, e.sql(e.fin, `CREATE TABLE fin_accounts (id INTEGER PRIMARY KEY, name TEXT)`, "request_id", "a"), obs.OK)
	want(t, e.sql(e.fin, `CREATE TABLE fin_leads (id INTEGER PRIMARY KEY, account INTEGER REFERENCES fin_accounts(id))`, "request_id", "l"), obs.OK)
	a := e.sql(e.fin, `SELECT l.id, a.name FROM fin_leads l JOIN fin_accounts a ON a.id = l.account`)
	want(t, a, obs.OK)
	if strings.Contains(a.Render(), "record op=describe") {
		t.Fatalf("a join offered describes:\n%s", a.Render())
	}
	a = e.sql(e.fin, `SELECT * FROM fin_leads`)
	has(t, a, "record op=describe table=fin_leads")
}
