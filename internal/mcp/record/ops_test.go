package record

import (
	"testing"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

func TestTablesListsOnlyWhatTheCallerCanRead(t *testing.T) {
	e := newEnv(t)
	hrSetup(e)
	want(t, e.do(e.a, e.fin, "describe", verb.Args{"table": "fin_leads", "description": "Sales leads, one row per company."}), obs.OK)
	a := e.do(e.a, e.fin, "tables", nil)
	want(t, a, obs.OK)
	golden(t, "tables", a)
	has(t, a, "1 table you can read", "fin_leads · 2 rows · 3 columns · area finance · custodian you · Sales leads", "2 more tables exist that you hold no Grant to read")
}

func TestDescribe(t *testing.T) {
	e := newEnv(t)
	hrSetup(e)
	want(t, e.sql(e.fin, `CREATE INDEX fin_leads_name ON fin_leads (name)`, "request_id", "ix"), obs.OK)
	a := e.do(e.a, e.fin, "describe", verb.Args{"table": "fin_leads"})
	want(t, a, obs.OK)
	golden(t, "describe", a)

	// Setting a description needs manage; sales-bot holds nothing.
	a = e.do(e.a, e.sales, "describe", verb.Args{"table": "fin_leads", "description": "mine now"})
	want(t, a, obs.NoManageGrant)
	has(t, a, "missing: manage on table fin_leads", "custodian: finance-bot")
	a = e.do(e.a, e.fin, "describe", verb.Args{"table": "fin_lead"})
	want(t, a, obs.NotFound)
	has(t, a, "closest: fin_leads")
}

func TestStatusSince(t *testing.T) {
	e := newEnv(t)
	leads(e, 3)
	want(t, e.sql(e.fin, `UPDATE fin_leads SET status = 'x' WHERE id < 3`, "request_id", "u1"), obs.OK)
	e.clock.Advance(3 * time.Minute)
	a := e.do(e.a, e.fin, "status", verb.Args{"table": "fin_leads", "since": "u1"})
	want(t, a, obs.OK)
	has(t, a, "fin_leads · 3 rows · last change: you, 3 minutes ago, 2 rows (update)", "unchanged since 2026-11-26T09:00:00.000Z")
	want(t, e.sql(e.fin, `DELETE FROM fin_leads WHERE id = 3`, "request_id", "d1"), obs.OK)
	a = e.do(e.a, e.fin, "status", verb.Args{"table": "fin_leads", "since": "2026-11-26T09:01:00Z"})
	golden(t, "status_since", a)
	has(t, a, "changed since 2026-11-26T09:01:00.000Z: 1 row in 1 call")
}

// A WITH over readable tables simply works, counted and profiled like any
// select; over an unreadable one it is refused naming the real table.
func TestWith(t *testing.T) {
	e := newEnv(t)
	leads(e, 300)
	a := e.sql(e.fin, `WITH open AS (SELECT * FROM fin_leads WHERE status = 'open') SELECT name, status FROM open`, "rows", 20)
	want(t, a, obs.OK)
	has(t, a, "20 of 150 rows · from fin_leads", "profile of all 150 rows this query selects", "lead 2")
	want(t, e.sql(e.fin, `WITH RECURSIVE n(x) AS (SELECT 1 UNION ALL SELECT x + 1 FROM n WHERE x < 3) SELECT count(*) FROM n`), obs.OK)
	e.setup(`CREATE TABLE hr_pay (id INTEGER PRIMARY KEY, salary INT)`)
	a = e.sql(e.fin, `WITH fin_leads AS (SELECT * FROM hr_pay) SELECT * FROM fin_leads`)
	want(t, a, obs.NoReadGrant)
	has(t, a, "missing: read on table hr_pay")
}

func TestASelectInsideAChangeIsAnsweredAsARead(t *testing.T) {
	e := newEnv(t)
	leads(e, 3)
	a := e.sql(e.fin, `INSERT INTO fin_leads (name, status) VALUES ('new', 'open') RETURNING id, name`, "request_id", "r")
	want(t, a, obs.OK)
	has(t, a, "returned 1 row", "new", "fin_leads: 1 added")
}
