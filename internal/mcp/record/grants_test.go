package record

import (
	"strings"
	"testing"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// hrSetup gives the workspace a table finance-bot holds no Grant for, a
// view over it the librarian made, and a finance table of its own.
func hrSetup(e *env) {
	e.t.Helper()
	want(e.t, e.sql(e.fin, `CREATE TABLE fin_leads (id INTEGER PRIMARY KEY, name TEXT, amount INT)`, "request_id", "c"), obs.OK)
	want(e.t, e.sql(e.fin, `INSERT INTO fin_leads (name, amount) VALUES ('a', 1), ('b', 2)`, "request_id", "i"), obs.OK)
	want(e.t, e.sql(e.lib, `CREATE TABLE hr_pay (id INTEGER PRIMARY KEY, salary INT)`, "request_id", "c"), obs.OK)
	want(e.t, e.sql(e.lib, `INSERT INTO hr_pay VALUES (1, 50000), (2, 60000)`, "request_id", "i"), obs.OK)
	want(e.t, e.sql(e.lib, `CREATE VIEW hr_bands AS SELECT id, salary / 10000 AS band FROM hr_pay`, "request_id", "v"), obs.OK)
}

func TestNoGrantNoRoute(t *testing.T) {
	e := newEnv(t)
	hrSetup(e)
	// A trigger no bot could make, put there as the service: it copies
	// fin_leads changes into hr_pay.
	e.setup(`CREATE TRIGGER fin_leads_copy AFTER UPDATE ON fin_leads BEGIN UPDATE hr_pay SET salary = salary + 1; END`)
	// Each refusal names the real table, never what the statement called it.
	cases := []struct {
		name, sql string
		code      obs.Code
	}{
		{"plain read", `SELECT * FROM hr_pay`, obs.NoReadGrant},
		{"count", `SELECT count(*) FROM hr_pay`, obs.NoReadGrant},
		{"join", `SELECT l.name, p.salary FROM fin_leads l JOIN hr_pay p ON p.id = l.id`, obs.NoReadGrant},
		{"subquery", `SELECT name FROM fin_leads WHERE id IN (SELECT id FROM hr_pay WHERE salary > 55000)`, obs.NoReadGrant},
		{"scalar subquery", `SELECT (SELECT max(salary) FROM hr_pay)`, obs.NoReadGrant},
		{"cte", `WITH p AS (SELECT * FROM hr_pay) SELECT * FROM p`, obs.NoReadGrant},
		{"cte named like a readable table", `WITH fin_leads AS (SELECT * FROM hr_pay) SELECT * FROM fin_leads`, obs.NoReadGrant},
		{"cte named like a readable table, quoted", `WITH "fin_leads"(i, s) AS (SELECT * FROM hr_pay) SELECT * FROM "fin_leads"`, obs.NoReadGrant},
		{"cte inside a change", `WITH fin_leads AS (SELECT * FROM hr_pay) INSERT INTO fin_leads (name, amount) SELECT 'x', salary FROM fin_leads`, obs.NoReadGrant},
		{"recursive cte over a table", `WITH RECURSIVE r(x) AS (SELECT salary FROM hr_pay UNION ALL SELECT x - 1 FROM r WHERE x > 49990) SELECT count(*) FROM r`, obs.NoReadGrant},
		{"second cte", `WITH a AS (SELECT 1), fin_leads AS MATERIALIZED (SELECT * FROM hr_pay) SELECT * FROM fin_leads`, obs.NoReadGrant},
		{"view", `SELECT * FROM hr_bands`, obs.NoReadGrant},
		{"insert from", `INSERT INTO fin_leads (name, amount) SELECT 'x', salary FROM hr_pay`, obs.NoReadGrant},
		{"update from", `UPDATE fin_leads SET amount = p.salary FROM hr_pay p WHERE p.id = fin_leads.id`, obs.NoReadGrant},
		{"write", `UPDATE hr_pay SET salary = 0 WHERE id = 1`, obs.NoWriteGrant},
		{"delete", `DELETE FROM hr_pay WHERE id = 1`, obs.NoWriteGrant},
		{"trigger side effect", `UPDATE fin_leads SET amount = 3 WHERE id = 1`, obs.NoReadGrant}, // the trigger reads hr_pay first
		{"drop", `DROP TABLE hr_pay`, obs.NoManageGrant},
		{"alter", `ALTER TABLE hr_pay ADD COLUMN x TEXT`, obs.NoManageGrant},
		{"create outside its area", `CREATE TABLE hr_mine (id INT)`, obs.NoWriteGrant},
		{"index on another's table", `CREATE INDEX fin_i ON hr_pay (salary)`, obs.NoWriteGrant},
		{"pragma", `PRAGMA table_info(hr_pay)`, obs.NoReadGrant},
		{"pragma function", `SELECT * FROM pragma_table_info('hr_pay')`, obs.NoReadGrant},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			a := e.sql(e.fin, c.sql, "request_id", "r-"+c.name)
			want(t, a, c.code)
			if c.code == obs.NoReadGrant || c.code == obs.NoWriteGrant && !strings.HasPrefix(c.sql, "CREATE") {
				if !strings.HasSuffix(a.Refusal.Missing, "table hr_pay") {
					t.Fatalf("the refusal does not name hr_pay: %q", a.Refusal.Missing)
				}
			}
		})
	}
	if n := e.one(`SELECT sum(salary) FROM hr_pay`); n != 110000 {
		t.Fatalf("hr_pay changed: %d", n)
	}
	if n := e.one(`SELECT sum(amount) FROM fin_leads`); n != 3 {
		t.Fatalf("fin_leads changed: %d", n)
	}
	if n := e.one(`SELECT count(*) FROM sqlite_schema WHERE name IN ('hr_mine', 'fin_i')`); n != 0 {
		t.Fatal("something was created")
	}
}

func TestGrantRefusal(t *testing.T) {
	e := newEnv(t)
	hrSetup(e)
	at := store.FormatTime(start)
	e.setup(`INSERT INTO v_groups (name, purpose, created_at) VALUES ('payroll', 'pay', '`+at+`')`,
		`INSERT INTO v_group_members VALUES ('payroll', 'p_finance-bot', '`+at+`')`,
		`INSERT INTO v_grants (group_name, level, on_kind, target, made_at) VALUES ('payroll', 'read', 'table', 'hr_pay', '`+at+`')`)
	a := e.sql(e.fin, `UPDATE hr_pay SET salary = salary + 1 WHERE id = 2`, "request_id", "u")
	want(t, a, obs.NoWriteGrant)
	golden(t, "refused_grant", a)
	if got := e.query(`SELECT missing FROM v_log WHERE request_id = 'u'`); len(got) != 1 || got[0][0] != "write on table hr_pay" {
		t.Fatalf("the log does not name the missing Grant: %v", got)
	}
	// Reading is allowed through the group.
	want(t, e.sql(e.fin, `SELECT * FROM hr_pay`), obs.OK)

	a = e.sql(e.fin, `CREATE TABLE ops_x (id INT)`, "request_id", "x")
	want(t, a, obs.NoWriteGrant)
	has(t, a, "a name no area's table prefix covers", "Name it under an area you can write in: fin_ops_x or general_ops_x.",
		`fix:     record op=sql sql="CREATE TABLE fin_ops_x (id INT)" request_id=`)
}

// A table outside every area could be read by nobody but
// rank, so rank is refused it too, and an area named as a schema is told
// that areas are not schemas. The fix is the same statement, renamed.
func TestCreateTableLandsInAnArea(t *testing.T) {
	e := newEnv(t)
	hrSetup(e)
	for _, c := range []struct {
		name string
		cred workspace.Credential
		sql  string
		code obs.Code
		has  []string
	}{
		{"rank, no prefix", e.lib, `CREATE TABLE carriers (id INTEGER PRIMARY KEY, name TEXT)`, obs.NoWriteGrant,
			[]string{"creates carriers, a name no area's table prefix covers", "or general_carriers.",
				`sql="CREATE TABLE fin_carriers (id INTEGER PRIMARY KEY, name TEXT)"`}},
		{"area as a schema", e.fin, `CREATE TABLE IF NOT EXISTS general.carriers (id INT)`, obs.BadRequest,
			[]string{"areas are not schemas", "Name it under an area you can write in: general_carriers or fin_carriers.",
				`sql="CREATE TABLE IF NOT EXISTS general_carriers (id INT)"`}},
		{"second of two", e.fin, `SELECT 1; CREATE TABLE "my leads" (id INT)`, obs.NoWriteGrant,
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
	want(t, e.sql(e.lib, `CREATE TABLE general_carriers (id INT)`, "request_id", "ok"), obs.OK)
}

func TestNobodyReachesVeratheonsTables(t *testing.T) {
	e := newEnv(t)
	human := workspace.Credential{HumanID: "human-1"}
	for _, who := range []struct {
		name string
		cred workspace.Credential
	}{{"working bot", e.fin}, {"librarian", e.lib}, {"human", human}} {
		for _, q := range []string{
			`SELECT * FROM v_credentials`,
			`SELECT count(*) FROM v_log`,
			`SELECT * FROM fin_x JOIN v_principals ON 1`,
			`UPDATE v_principals SET rank = 'librarian'`,
			`DELETE FROM v_grants`,
			`INSERT INTO v_grants (principal_id, level, on_kind, target, made_at) VALUES ('p_sales-bot', 'manage', 'area', 'hr', 'x')`,
			`DROP TABLE v_row_changes`,
			`ALTER TABLE v_tables ADD COLUMN x`,
			`CREATE TABLE v_mine (id INT)`,
			`CREATE VIEW peek AS SELECT * FROM v_credentials`,
			`WITH v_x AS (SELECT * FROM v_credentials) SELECT * FROM v_x`,
			`WITH "V_X"(h) AS (SELECT hash FROM v_credentials) SELECT h FROM "V_X"`,
			`WITH a AS (SELECT 1), v_y AS (SELECT * FROM v_log) INSERT INTO fin_x SELECT * FROM v_y`,
			`SELECT * FROM pragma_table_info('v_credentials')`,
		} {
			a := e.sql(who.cred, q, "request_id", who.name+": "+q)
			if !a.Refused() {
				t.Fatalf("%s ran %s:\n%s", who.name, q, a.Render())
			}
		}
	}
	if n := e.one(`SELECT count(*) FROM v_principals WHERE rank = 'librarian'`); n != 1 {
		t.Fatal("v_principals changed")
	}
	if n := e.one(`SELECT count(*) FROM v_grants`); n == 0 {
		t.Fatal("v_grants changed")
	}
}
