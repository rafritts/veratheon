package record

import (
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/storage/memstore"
	"github.com/rafritts/veratheon-tyrant/internal/store"
)

var confirmArg = regexp.MustCompile(`confirm=([a-z2-9]{8}-[a-z2-9]{16})`)

func codeOf(t *testing.T, a answer.Answer) string {
	t.Helper()
	m := confirmArg.FindStringSubmatch(a.Render())
	if m == nil {
		t.Fatalf("no confirmation code in:\n%s", a.Render())
	}
	return m[1]
}

// leads makes fin_leads with n rows, status 'open' for even ids.
func leads(e *env, n int) {
	e.t.Helper()
	want(e.t, e.sql(e.fin, `CREATE TABLE fin_leads (id INTEGER PRIMARY KEY, name TEXT, status TEXT)`, "request_id", "c"), obs.OK)
	e.setup(`INSERT INTO fin_leads (id, name, status)
		WITH RECURSIVE k(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM k WHERE i < ` + itoaPlainT(n) + `)
		SELECT i, 'lead ' || i, CASE i % 2 WHEN 0 THEN 'open' ELSE 'won' END FROM k`)
}

func itoaPlainT(n int) string { return regexp.MustCompile(`,`).ReplaceAllString(count(int64(n)), "") }

func TestRiskyDeleteIsPreviewedThenConfirmedOnce(t *testing.T) {
	e := newEnv(t)
	leads(e, 5)
	del := `DELETE FROM fin_leads`
	a := e.sql(e.fin, del, "request_id", "d1")
	want(t, a, obs.NeedsConfirm)
	golden(t, "risky_preview", a)
	if n := e.one(`SELECT count(*) FROM fin_leads`); n != 5 {
		t.Fatalf("the preview applied something: %d rows left", n)
	}
	code := codeOf(t, a)

	// Not for another statement, nor for another caller.
	want(t, e.sql(e.fin, `DELETE FROM fin_leads WHERE 1`, "request_id", "d2", "confirm", code), obs.OK) // not risky: 5 rows, has a WHERE
	leads2(e)
	b := e.sql(e.fin, `DELETE FROM fin_leads `, "request_id", "d3", "confirm", code)
	want(t, b, obs.NeedsConfirm)
	has(t, b, "does not match")
	e.setup(`INSERT INTO v_grants (principal_id, level, on_kind, target, made_at) VALUES ('p_sales-bot', 'write', 'area', 'finance', '` + store.FormatTime(start) + `')`)
	b = e.sql(e.sales, del, "request_id", "s1", "confirm", code)
	want(t, b, obs.NeedsConfirm)

	// A fresh code for the right statement and caller works once.
	a = e.sql(e.fin, del, "request_id", "d4")
	code = codeOf(t, a)
	c := e.sql(e.fin, del, "request_id", "d5", "confirm", code)
	want(t, c, obs.OK)
	golden(t, "risky_confirmed", c)
	if n := e.one(`SELECT count(*) FROM fin_leads`); n != 0 {
		t.Fatalf("%d rows left after the confirmed delete", n)
	}
	leads2(e)
	again := e.sql(e.fin, del, "request_id", "d6", "confirm", code)
	want(t, again, obs.Conflict)
	has(t, again, "already used")
	if n := e.one(`SELECT count(*) FROM fin_leads`); n != 3 {
		t.Fatal("a used code applied again")
	}
}

// leads2 puts three rows back into fin_leads.
func leads2(e *env) {
	e.setup(`DELETE FROM fin_leads`, `INSERT INTO fin_leads (id, name, status) VALUES (1, 'a', 'open'), (2, 'b', 'open'), (3, 'c', 'won')`)
}

func TestConfirmationLapses(t *testing.T) {
	e := newEnv(t)
	leads(e, 3)
	a := e.sql(e.fin, `UPDATE fin_leads SET status = 'lost'`, "request_id", "u1")
	want(t, a, obs.NeedsConfirm)
	code := codeOf(t, a)
	e.clock.Advance(ConfirmLasts + time.Second)
	b := e.sql(e.fin, `UPDATE fin_leads SET status = 'lost'`, "request_id", "u2", "confirm", code)
	want(t, b, obs.NeedsConfirm)
	has(t, b, "had lapsed")
	if n := e.one(`SELECT count(*) FROM fin_leads WHERE status = 'lost'`); n != 0 {
		t.Fatal("a lapsed code applied the change")
	}
}

func TestConfirmationIsForTheRowsPreviewed(t *testing.T) {
	e := newEnv(t)
	leads(e, 3)
	a := e.sql(e.fin, `DELETE FROM fin_leads`, "request_id", "d1")
	code := codeOf(t, a)
	e.setup(`INSERT INTO fin_leads (id, name, status) VALUES (9, 'late', 'open')`)
	b := e.sql(e.fin, `DELETE FROM fin_leads`, "request_id", "d2", "confirm", code)
	want(t, b, obs.NeedsConfirm)
	has(t, b, "have changed since", "4 removed")
}

func TestMoreThanHalfOfABigTableIsRisky(t *testing.T) {
	e := newEnv(t)
	leads(e, 300)
	a := e.sql(e.fin, `UPDATE fin_leads SET status = 'lost' WHERE id > 100`, "request_id", "u")
	want(t, a, obs.NeedsConfirm)
	has(t, a, "it changes 200 of the 300 rows of fin_leads")
	want(t, e.sql(e.fin, `UPDATE fin_leads SET status = 'lost' WHERE id > 200`, "request_id", "u2"), obs.OK)
}

func TestDropIsRiskyAndKeepsAMarkedCopy(t *testing.T) {
	e := newEnv(t)
	leads(e, 3)
	a := e.sql(e.fin, `DROP TABLE fin_leads`, "request_id", "x1")
	want(t, a, obs.NeedsConfirm)
	has(t, a, "it drops table fin_leads", "a copy of the whole workspace would be kept first")
	marked := e.marked()
	b := e.sql(e.fin, `DROP TABLE fin_leads`, "request_id", "x2", "confirm", codeOf(t, a))
	want(t, b, obs.OK)
	golden(t, "drop", b)
	if got := e.marked(); got != marked+1 {
		t.Fatalf("marked copies %d, want %d", got, marked+1)
	}
	if n := e.one(`SELECT count(*) FROM v_tables WHERE name = 'fin_leads'`) + e.one(`SELECT count(*) FROM v_custody WHERE target = 'fin_leads'`); n != 0 {
		t.Fatal("a dropped table is still registered")
	}
	if n := e.one(`SELECT count(*) FROM v_schema_changes WHERE tbl = 'fin_leads' AND kind = 'drop_table' AND marked_copy = 1 AND shape_after IS NULL AND shape_before LIKE 'CREATE TABLE fin_leads%'`); n != 1 {
		t.Fatal("the drop is not recorded with its shape and marked copy")
	}
}

func TestExpectRows(t *testing.T) {
	e := newEnv(t)
	leads(e, 4)
	a := e.sql(e.fin, `UPDATE fin_leads SET status = 'lost' WHERE status = 'open'`, "request_id", "u1", "expect_rows", 3)
	want(t, a, obs.Conflict)
	has(t, a, "expect_rows=3, but 2 rows would change", "Nothing was applied", "status \"open\" → \"lost\"")
	if n := e.one(`SELECT count(*) FROM fin_leads WHERE status = 'lost'`); n != 0 {
		t.Fatal("a mismatched expect_rows applied the change")
	}
	want(t, e.sql(e.fin, `UPDATE fin_leads SET status = 'lost' WHERE status = 'open'`, "request_id", "u2", "expect_rows", 2), obs.OK)
	if n := e.one(`SELECT count(*) FROM fin_leads WHERE status = 'lost'`); n != 2 {
		t.Fatal("a matching expect_rows did not apply")
	}
}

func TestDryRunAppliesNothing(t *testing.T) {
	e := newEnv(t)
	leads(e, 4)
	uploads := e.store.Count(memstore.OpPut)
	a := e.sql(e.fin, `UPDATE fin_leads SET status = 'lost' WHERE id IN (1, 2)`, "dry_run", true)
	want(t, a, obs.OK)
	golden(t, "dry_run", a)
	if n := e.one(`SELECT count(*) FROM fin_leads WHERE status = 'lost'`); n != 0 {
		t.Fatal("a dry run applied the change")
	}
	if n := e.one(`SELECT count(*) FROM v_row_changes WHERE tbl = 'fin_leads'`); n != 0 {
		t.Fatal("a dry run recorded row changes")
	}
	if got := e.store.Count(memstore.OpPut); got != uploads {
		t.Fatalf("a dry run uploaded: %d puts, want %d", got, uploads)
	}
	a = e.sql(e.fin, `DROP TABLE fin_leads`, "dry_run", true)
	want(t, a, obs.OK)
	has(t, a, "would need confirming", "it drops table fin_leads", "would be kept first")
	if n := e.one(`SELECT count(*) FROM sqlite_schema WHERE name = 'fin_leads'`); n != 1 {
		t.Fatal("a dry run dropped the table")
	}
}

// A dry run uses up no request_id, so the real call it offers keeps the
// one the caller chose: a generated rq_… in its place confused a bot.
func TestADryRunKeepsTheCallersRequestID(t *testing.T) {
	e := newEnv(t)
	leads(e, 4)
	a := e.sql(e.fin, `UPDATE fin_leads SET status = 'lost' WHERE id = 1`, "dry_run", true, "request_id", "move-leads-1")
	want(t, a, obs.OK)
	has(t, a, "request_id=move-leads-1")
	if strings.Contains(a.Render(), "request_id=rq_") {
		t.Fatalf("the dry run offered a new request_id:\n%s", a.Render())
	}
	a = e.sql(e.fin, `UPDATE fin_leads SET status = 'lost' WHERE id = 1`, "request_id", "move-leads-1")
	want(t, a, obs.OK)
	if n := e.one(`SELECT count(*) FROM fin_leads WHERE status = 'lost'`); n != 1 {
		t.Fatal("the real call after the dry run did not apply")
	}
}
