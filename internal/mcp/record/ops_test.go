package record

import (
	"testing"
	"time"

	"github.com/rafritts/veratheon/internal/mcp/verb"
	"github.com/rafritts/veratheon/internal/obs"
)

func hrSetup(e *env) {
	e.t.Helper()
	want(e.t, e.sql(e.tyrant, `CREATE TABLE fin_leads (id INTEGER PRIMARY KEY, name TEXT, amount INT)`, "request_id", "c1"), obs.OK)
	want(e.t, e.sql(e.tyrant, `INSERT INTO fin_leads (name, amount) VALUES ('a', 1), ('b', 2)`, "request_id", "i1"), obs.OK)
	want(e.t, e.sql(e.tyrant, `CREATE TABLE hr_pay (id INTEGER PRIMARY KEY, salary INT)`, "request_id", "c2"), obs.OK)
	want(e.t, e.sql(e.tyrant, `INSERT INTO hr_pay VALUES (1, 50000), (2, 60000)`, "request_id", "i2"), obs.OK)
	want(e.t, e.sql(e.tyrant, `CREATE VIEW hr_bands AS SELECT id, salary / 10000 AS band FROM hr_pay`, "request_id", "v1"), obs.OK)
}

func TestTablesListsWorkspaceTables(t *testing.T) {
	e := newEnv(t)
	hrSetup(e)
	want(t, e.do(e.a, e.tyrant, "describe", verb.Args{"table": "fin_leads", "description": "Sales leads, one row per company."}), obs.OK)
	a := e.do(e.a, e.tyrant, "tables", nil)
	want(t, a, obs.OK)
	golden(t, "tables", a)
	has(t, a, "3 tables", "fin_leads · 2 rows · 3 columns · area finance · Sales leads", "hr_pay · 2 rows · 2 columns · area hr")

	fin := e.do(e.a, e.tyrant, "tables", verb.Args{"area": "finance"})
	want(t, fin, obs.OK)
	has(t, fin, "1 table in area finance", "fin_leads")
}

func TestDescribe(t *testing.T) {
	e := newEnv(t)
	hrSetup(e)
	want(t, e.sql(e.tyrant, `CREATE INDEX fin_leads_name ON fin_leads (name)`, "request_id", "ix"), obs.OK)
	a := e.do(e.a, e.tyrant, "describe", verb.Args{"table": "fin_leads"})
	want(t, a, obs.OK)
	golden(t, "describe", a)

	// Setting a description works, and a near-miss table name offers closest.
	want(t, e.do(e.a, e.human, "describe", verb.Args{"table": "fin_leads", "description": "Leads list"}), obs.OK)
	a = e.do(e.a, e.tyrant, "describe", verb.Args{"table": "fin_lead"})
	want(t, a, obs.NotFound)
	has(t, a, "closest: fin_leads")
}

func TestStatusSince(t *testing.T) {
	e := newEnv(t)
	leads(e, 3)
	want(t, e.sql(e.tyrant, `UPDATE fin_leads SET status = 'x' WHERE id < 3`, "request_id", "u1"), obs.OK)
	e.clock.Advance(3 * time.Minute)
	a := e.do(e.a, e.tyrant, "status", verb.Args{"table": "fin_leads", "since": "u1"})
	want(t, a, obs.OK)
	has(t, a, "fin_leads · 3 rows · last change: you, 3 minutes ago, 2 rows (update)", "unchanged since 2026-11-26T09:00:00.000Z")
	want(t, e.sql(e.tyrant, `DELETE FROM fin_leads WHERE id = 3`, "request_id", "d1"), obs.OK)
	a = e.do(e.a, e.tyrant, "status", verb.Args{"table": "fin_leads", "since": "2026-11-26T09:01:00Z"})
	golden(t, "status_since", a)
	has(t, a, "changed since 2026-11-26T09:01:00.000Z: 1 row in 1 call")
}

// A WITH over workspace tables simply works, counted and profiled like any
// select; over Veratheon's own tables it is refused naming the real table.
func TestWith(t *testing.T) {
	e := newEnv(t)
	leads(e, 300)
	a := e.sql(e.tyrant, `WITH open AS (SELECT * FROM fin_leads WHERE status = 'open') SELECT name, status FROM open`, "rows", 20)
	want(t, a, obs.OK)
	has(t, a, "20 of 150 rows · from fin_leads", "profile of all 150 rows this query selects", "lead 2")
	want(t, e.sql(e.tyrant, `WITH RECURSIVE n(x) AS (SELECT 1 UNION ALL SELECT x + 1 FROM n WHERE x < 3) SELECT count(*) FROM n`), obs.OK)
	a = e.sql(e.tyrant, `WITH fin_leads AS (SELECT * FROM v_principals) SELECT * FROM fin_leads`)
	want(t, a, obs.SQLNotAllowed)
	has(t, a, "v_principals")
}

func TestASelectInsideAChangeIsAnsweredAsARead(t *testing.T) {
	e := newEnv(t)
	leads(e, 3)
	a := e.sql(e.tyrant, `INSERT INTO fin_leads (name, status) VALUES ('new', 'open') RETURNING id, name`, "request_id", "r")
	want(t, a, obs.OK)
	has(t, a, "returned 1 row", "new", "fin_leads: 1 added")
}
