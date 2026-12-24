package record

import (
	"testing"

	"github.com/rafritts/veratheon/internal/obs"
	"github.com/rafritts/veratheon/internal/workspace"
)

// A table outside every area has no area prefix, and an area named as a
// schema is told that areas are not schemas. The fix is the same statement,
// renamed.
func TestCreateTableLandsInAnArea(t *testing.T) {
	e := newEnv(t)
	for _, c := range []struct {
		name string
		cred workspace.Credential
		sql  string
		code obs.Code
		has  []string
	}{
		{"no prefix", e.tyrant, `CREATE TABLE carriers (id INTEGER PRIMARY KEY, name TEXT)`, obs.BadRequest,
			[]string{"creates carriers, a name no area's table prefix covers", "or general_carriers.",
				`sql="CREATE TABLE fin_carriers (id INTEGER PRIMARY KEY, name TEXT)"`}},
		{"area as a schema", e.tyrant, `CREATE TABLE IF NOT EXISTS general.carriers (id INT)`, obs.BadRequest,
			[]string{"areas are not schemas", "Name it under an area: general_carriers, fin_carriers or hr_carriers.",
				`sql="CREATE TABLE IF NOT EXISTS general_carriers (id INT)"`}},
		{"second of two", e.human, `SELECT 1; CREATE TABLE "my leads" (id INT)`, obs.BadRequest,
			[]string{"Statement 2 of 2 creates my leads", `sql="SELECT 1; CREATE TABLE \"fin_my leads\" (id INT)"`}},
	} {
		t.Run(c.name, func(t *testing.T) {
			a := e.sql(c.cred, c.sql, "request_id", "r-"+c.name)
			want(t, a, c.code)
			has(t, a, c.has...)
		})
	}
	if n := e.one(`SELECT count(*) FROM sqlite_schema WHERE name LIKE '%carriers%'`); n != 0 {
		t.Fatal("a table was created")
	}
	want(t, e.sql(e.tyrant, `CREATE TABLE general_carriers (id INT)`, "request_id", "ok"), obs.OK)
}

func TestNobodyReachesVeratheonsTables(t *testing.T) {
	e := newEnv(t)
	want(t, e.sql(e.tyrant, `CREATE TABLE fin_x (id INTEGER PRIMARY KEY, v TEXT)`, "request_id", "c"), obs.OK)
	for _, who := range []struct {
		name string
		cred workspace.Credential
	}{{"tyrant", e.tyrant}, {"human", e.human}} {
		for _, q := range []string{
			`SELECT * FROM v_principals`,
			`SELECT count(*) FROM v_log`,
			`SELECT * FROM fin_x JOIN v_principals ON 1`,
			`UPDATE v_principals SET name = 'other'`,
			`DELETE FROM v_areas`,
			`INSERT INTO v_principals (id, name, kind, created_at) VALUES ('x', 'x', 'agent', 'x')`,
			`DROP TABLE v_row_changes`,
			`ALTER TABLE v_tables ADD COLUMN x`,
			`CREATE TABLE v_mine (id INT)`,
			`CREATE VIEW fin_peek AS SELECT * FROM v_principals`,
			`WITH v_x AS (SELECT * FROM v_principals) SELECT * FROM v_x`,
			`WITH "V_X"(n) AS (SELECT name FROM v_principals) SELECT n FROM "V_X"`,
			`WITH a AS (SELECT 1), v_y AS (SELECT id, name FROM v_principals) INSERT INTO fin_x SELECT * FROM v_y`,
			`SELECT * FROM pragma_table_info('v_principals')`,
		} {
			a := e.sql(who.cred, q, "request_id", who.name+": "+q)
			if !a.Refused() {
				t.Fatalf("%s ran %s:\n%s", who.name, q, a.Render())
			}
		}
	}
	if n := e.one(`SELECT count(*) FROM v_principals WHERE name = 'other'`); n != 0 {
		t.Fatal("v_principals changed")
	}
	if n := e.one(`SELECT count(*) FROM v_areas`); n == 0 {
		t.Fatal("v_areas changed")
	}
}
