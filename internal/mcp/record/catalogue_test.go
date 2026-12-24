package record

import (
	"strings"
	"testing"

	"github.com/rafritts/veratheon/internal/mcp/verb"
	"github.com/rafritts/veratheon/internal/obs"
	"github.com/rafritts/veratheon/internal/workspace"
)

// SELECT name FROM sqlite_master once listed every table in the file,
// including Veratheon's own v_* tables. The catalogue a caller reads holds
// only workspace tables.
func TestTheCatalogueShowsOnlyWorkspaceTables(t *testing.T) {
	e := newEnv(t)
	e.setup(
		`CREATE TABLE fin_leads (id INTEGER PRIMARY KEY, name TEXT UNIQUE)`,
		`CREATE INDEX fin_leads_name_i ON fin_leads (name)`,
		`CREATE TABLE hr_pay (id INTEGER PRIMARY KEY, salary INT)`,
	)
	secret := []string{"v_", "sqlite_sequence"}
	sees := []string{"fin_leads", "fin_leads_name_i", "hr_pay", "sqlite_autoindex_fin_leads_1"}
	for _, c := range []struct {
		who  string
		cred workspace.Credential
	}{{"tyrant", e.tyrant}, {"human", e.human}} {
		for _, q := range []string{
			`SELECT type, name, tbl_name FROM sqlite_master`,
			`SELECT name, sql FROM SQLITE_SCHEMA WHERE type = 'table' ORDER BY name`,
			`SELECT m.name FROM main."sqlite_master" AS m WHERE m.type IN ('table', 'index')`,
			`SELECT sqlite_schema.name FROM sqlite_schema`,
			`SELECT name FROM sqlite_master m JOIN sqlite_schema s USING (name)`,
			`WITH t AS (SELECT name FROM sqlite_master) SELECT count(*) AS n, group_concat(name) AS names FROM t`,
			`SELECT p.name FROM sqlite_master m, pragma_table_info(m.name) p WHERE m.type = 'table'`,
		} {
			a := e.sql(c.cred, q, "rows", 200)
			if a.Refused() {
				t.Fatalf("%s: %s refused:\n%s", c.who, q, a.Render())
			}
			text := a.Render()
			for _, s := range secret {
				if strings.Contains(text, s) {
					t.Errorf("%s: %s shows %q:\n%s", c.who, q, s, text)
				}
			}
			has(t, a, catalogueNote, "record op=tables")
			if strings.Count(text, "record op=tables") != 2 {
				t.Errorf("record op=tables offered more than once:\n%s", text)
			}
		}
		a := e.sql(c.cred, `SELECT name FROM sqlite_master ORDER BY name`, "rows", 200)
		for _, s := range sees {
			has(t, a, s)
		}
	}

	// Spellings that are not replaced reach the closed catalogue, and a
	// statement that would keep it is refused; each points at record op=tables.
	for k, q := range []string{
		`SELECT name FROM 'sqlite_master'`,
		`CREATE TABLE fin_copy AS SELECT name, sql FROM sqlite_master`,
		`CREATE TABLE fin_copy AS SELECT name, sql FROM 'sqlite_master'`,
		`INSERT INTO fin_leads (name) SELECT name FROM sqlite_schema`,
		`INSERT INTO fin_leads (name) SELECT name FROM 'sqlite_master'`,
		`CREATE VIEW fin_cat AS SELECT name FROM sqlite_master`,
		`PRAGMA table_list`,
		`SELECT name FROM pragma_table_list`,
	} {
		a := e.sql(e.tyrant, q, "request_id", "rq_cat"+itoa(k))
		want(t, a, obs.SQLNotAllowed)
		has(t, a, "record op=tables")
		if text := a.Render(); strings.Contains(text, "v_") && !strings.Contains(text, "Veratheon's own") {
			t.Errorf("%s: the refusal names a table of ours:\n%s", q, text)
		}
	}
	if n := e.one(`SELECT count(*) FROM sqlite_schema WHERE name IN ('fin_copy', 'fin_cat')`); n != 0 {
		t.Fatalf("a refused statement made %d tables", n)
	}
	if n := e.one(`SELECT count(*) FROM fin_leads`); n != 0 {
		t.Fatalf("a refused INSERT added %d rows", n)
	}

	// Uploaded SQL files cannot read the real catalogue either.
	b := e.withFiles()
	for k, sqlText := range []string{
		`INSERT INTO fin_leads (name) SELECT name FROM sqlite_master;`,
		`INSERT INTO fin_leads (name) SELECT name FROM 'sqlite_master';`,
		`CREATE TABLE fin_copy AS SELECT name, sql FROM 'sqlite_schema';`,
	} {
		addr := e.ok(e.do(e.a, e.tyrant, "sql", verb.Args{"size": len(sqlText)}))
		file := e.upload(b, addr, []byte(sqlText))
		a := e.do(e.a, e.tyrant, "sql", verb.Args{"file": file, "request_id": "rq_catfile_" + itoa(k)})
		want(t, a, obs.SQLNotAllowed)
		has(t, a, "record op=tables")
	}

	// A name of the catalogue as a value is a value, in both reads and writes.
	has(t, e.sql(e.tyrant, `SELECT 'sqlite_master' AS word`), "sqlite_master")
	e.ok(e.sql(e.tyrant, `INSERT INTO fin_leads (name) VALUES ('sqlite_master')`, "request_id", "rq_catval"))
	// Making and changing tables, which reads the real catalogue inside
	// SQLite, still works after a closed read.
	for _, c := range []struct {
		who  string
		cred workspace.Credential
		stmt string
	}{
		{"tyrant", e.tyrant, `CREATE TABLE fin_notes (id INTEGER PRIMARY KEY, body TEXT)`},
		{"human", e.human, `ALTER TABLE fin_leads ADD COLUMN stage TEXT`},
	} {
		if a := e.sql(c.cred, c.stmt, "request_id", "rq_"+c.who); a.Refused() {
			t.Fatalf("%s after reading the catalogue:\n%s", c.stmt, a.Render())
		}
	}
}
