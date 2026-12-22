package record

import (
	"strings"
	"testing"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

func TestCreateInsertSelect(t *testing.T) {
	e := newEnv(t)
	a := e.sql(e.fin, `CREATE TABLE fin_leads (id INTEGER PRIMARY KEY, name TEXT NOT NULL, status TEXT)`, "request_id", "r1")
	want(t, a, obs.OK)
	has(t, a, "where:      area finance · custodian you")
	golden(t, "create", a)
	if n := e.one(`SELECT count(*) FROM v_tables WHERE name = 'fin_leads' AND area = 'finance' AND created_by = 'p_finance-bot'`); n != 1 {
		t.Fatal("table not registered")
	}
	if n := e.one(`SELECT count(*) FROM v_custody WHERE kind = 'table' AND target = 'fin_leads' AND custodian = 'p_finance-bot'`); n != 1 {
		t.Fatal("creator is not the custodian")
	}
	if n := e.one(`SELECT count(*) FROM v_schema_changes WHERE tbl = 'fin_leads' AND kind = 'create_table' AND shape_before IS NULL AND shape_after LIKE 'CREATE TABLE fin_leads%'`); n != 1 {
		t.Fatal("create not recorded as a shape change")
	}

	a = e.sql(e.fin, `INSERT INTO fin_leads (name, status) VALUES ('Acme', 'open'), ('Globex', 'won')`, "request_id", "r2")
	want(t, a, obs.OK)
	golden(t, "insert", a)

	a = e.sql(e.fin, `SELECT * FROM fin_leads ORDER BY id`)
	want(t, a, obs.OK)
	has(t, a, "all 2 rows · from fin_leads", "Acme", "Globex")
}

// A dry run of CREATE TABLE says where the table would land and who it
// would reach; the real answer says through which Grant another group
// reads it, as "also read by group finance" with no reason surprised a bot.
func TestCreateSaysWhereAndWhoReads(t *testing.T) {
	e := newEnv(t)
	e.setup(`INSERT INTO v_groups (name, purpose, created_at) VALUES ('auditors', 'audit', '2026-11-26T09:00:00.000Z')`,
		`INSERT INTO v_grants (group_name, level, on_kind, target, made_at) VALUES ('auditors', 'read', 'area', 'finance', '2026-11-26T09:00:00.000Z')`)
	a := e.sql(e.fin, `CREATE TABLE fin_deals (id INTEGER PRIMARY KEY)`, "dry_run", true)
	want(t, a, obs.OK)
	has(t, a, "fin_deals would land in area finance (tables named fin_…), with you as its custodian; also read by group auditors, through its read Grant on area finance")
	a = e.sql(e.fin, `CREATE TABLE fin_deals (id INTEGER PRIMARY KEY)`, "request_id", "d1")
	want(t, a, obs.OK)
	has(t, a, "where:      area finance · custodian you", "also read by group auditors, through its read Grant on area finance")
}

func TestWritesNeedARequestID(t *testing.T) {
	e := newEnv(t)
	a := e.sql(e.fin, `CREATE TABLE fin_x (id INTEGER PRIMARY KEY)`)
	want(t, a, obs.BadRequest)
	has(t, a, "carries a request_id you choose", "fix:", "request_id=rq_")
	if n := e.one(`SELECT count(*) FROM sqlite_schema WHERE name = 'fin_x'`); n != 0 {
		t.Fatal("the change was applied without a request_id")
	}
}

func TestReplayOfAnInsertInsertsOnce(t *testing.T) {
	e := newEnv(t)
	want(t, e.sql(e.fin, `CREATE TABLE fin_x (id INTEGER PRIMARY KEY, v TEXT)`, "request_id", "c"), obs.OK)
	first := e.sql(e.fin, `INSERT INTO fin_x (v) VALUES ('a')`, "request_id", "same")
	second := e.sql(e.fin, `INSERT INTO fin_x (v) VALUES ('a')`, "request_id", "same")
	if first.Render() != second.Render() {
		t.Fatalf("replay answered differently:\n%s\n---\n%s", first.Render(), second.Render())
	}
	if n := e.one(`SELECT count(*) FROM fin_x`); n != 1 {
		t.Fatalf("%d rows, want 1", n)
	}
	if n := e.one(`SELECT count(*) FROM v_row_changes WHERE tbl = 'fin_x'`); n != 1 {
		t.Fatalf("%d row changes recorded, want 1", n)
	}
}

func TestSeveralStatementsAreAllOrNothing(t *testing.T) {
	e := newEnv(t)
	want(t, e.sql(e.fin, `CREATE TABLE fin_x (id INTEGER PRIMARY KEY, v TEXT NOT NULL)`, "request_id", "c"), obs.OK)
	a := e.sql(e.fin, `INSERT INTO fin_x (v) VALUES ('a'); INSERT INTO fin_x (v) VALUES ('b'); INSERT INTO fin_x (v) VALUES (NULL)`, "request_id", "m")
	want(t, a, obs.BadRequest)
	has(t, a, "statement 3 of 3", "NOT NULL", "None of the statements were applied")
	if n := e.one(`SELECT count(*) FROM fin_x`); n != 0 {
		t.Fatalf("%d rows kept from a failed group", n)
	}
	if n := e.one(`SELECT count(*) FROM v_row_changes`); n != 0 {
		t.Fatalf("%d row changes kept from a failed group", n)
	}
	a = e.sql(e.fin, `INSERT INTO fin_x (v) VALUES ('a; b'); INSERT INTO fin_x (v) VALUES ('c')`, "request_id", "m2")
	want(t, a, obs.OK)
	has(t, a, "2 statements, applied as one", "fin_x: 2 added")
}

func TestSelectOfALargeTable(t *testing.T) {
	// The answer is compared with a golden file, so it must not depend on
	// how fast this machine is (the race detector slows it many times).
	old := callLimit
	callLimit = time.Minute
	t.Cleanup(func() { callLimit = old })
	e := newEnv(t)
	want(t, e.sql(e.fin, `CREATE TABLE fin_big (id INTEGER PRIMARY KEY, status TEXT, amount REAL, note TEXT)`, "request_id", "c"), obs.OK)
	e.setup(`INSERT INTO fin_big (id, status, amount, note)
		WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < 100000)
		SELECT i, CASE i % 10 WHEN 0 THEN 'lost' WHEN 1 THEN 'won' WHEN 2 THEN 'won' ELSE 'open' END, i * 1.5,
		       CASE WHEN i % 1000 = 0 THEN NULL ELSE printf('note number %d, which is a fairly long piece of text that goes on', i) END
		FROM n`)
	a := e.sql(e.fin, `SELECT * FROM fin_big`)
	want(t, a, obs.OK)
	golden(t, "select_large", a)
	if !strings.HasPrefix(a.Render(), "20 of 100,000 rows") {
		t.Fatalf("first line is not the honest count:\n%s", a.Render())
	}
	// The most rows a bot may ask for, each as wide as it can be shown:
	// the answer stays in its budget (do checks every answer) and says how
	// many rows it really shows.
	a = e.sql(e.fin, `SELECT *, note AS n2, note AS n3, note AS n4 FROM fin_big`, "rows", 200)
	want(t, a, obs.OK)
	has(t, a, "of 100,000 rows", "fit in one answer")
	first := strings.SplitN(a.Render(), " ", 2)[0]
	if first == "200" {
		t.Fatalf("claims to show 200 rows it cut:\n%.300s", a.Render())
	}
}

func TestAnswerBudgetHoldsForAHugeCell(t *testing.T) {
	e := newEnv(t)
	want(t, e.sql(e.fin, `CREATE TABLE fin_doc (id INTEGER PRIMARY KEY, body TEXT)`, "request_id", "c"), obs.OK)
	// Three rows of two 600 KB values: within the rows a call keeps (4 MB).
	e.setup(`INSERT INTO fin_doc (body) SELECT printf('%.*c', 600000, 'x') FROM (SELECT 1 UNION ALL SELECT 2 UNION ALL SELECT 3)`)
	a := e.sql(e.fin, `SELECT body, body AS again, length(body) FROM fin_doc`, "rows", 200)
	want(t, a, obs.OK)
	has(t, a, "all 3 rows", "600000", "cut at 2,000 characters", "select substr(body, 2001, 2000)")
	a = e.sql(e.fin, `UPDATE fin_doc SET body = body || 'y' WHERE id = 1`, "request_id", "u")
	want(t, a, obs.OK)
	if n := len(a.Render()); n > 4000 {
		t.Fatalf("a change of a 1 MB cell answered %d bytes", n)
	}
}

// A 200-character value must be readable whole, and the note on a wide
// result must work when it is followed as written: a bot once read such a
// value in 36-character slices, as the substr the hint offered was cut too.
func TestLongValuesCanBeReadInFull(t *testing.T) {
	e := newEnv(t)
	want(t, e.sql(e.fin, `CREATE TABLE fin_terms (id INTEGER PRIMARY KEY, statement TEXT)`, "request_id", "c"), obs.OK)
	long := strings.Repeat("Payment is due within thirty days. ", 6) // 210 characters
	e.setup(`INSERT INTO fin_terms (statement) WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < 10) SELECT '` + long + `' || i FROM n`)

	// One row: every value in full.
	a := e.sql(e.fin, `SELECT * FROM fin_terms WHERE id = 3`)
	want(t, a, obs.OK)
	has(t, a, "statement: "+long+"3")

	// Ten rows: still every value whole, since the answer fits.
	a = e.sql(e.fin, `SELECT * FROM fin_terms`)
	want(t, a, obs.OK)
	has(t, a, "under each row, in full: statement", "statement: "+long+"1", "statement: "+long+"10")
	nocut(t, a)

	// substr is a value like any other: its result is shown whole.
	a = e.sql(e.fin, `SELECT substr(statement, 1, 2000) FROM fin_terms WHERE id = 7`)
	want(t, a, obs.OK)
	has(t, a, long+"7")

	// Past the cap, the substr note is a working call.
	huge := strings.Repeat("abcdefghij", 450) // 4,500 characters
	e.setup(`INSERT INTO fin_terms (id, statement) VALUES (100, '` + huge + `')`)
	a = e.sql(e.fin, `SELECT statement FROM fin_terms WHERE id = 100`)
	want(t, a, obs.OK)
	has(t, a, "values of statement cut at 4,000 characters", "select substr(statement, 4001, 4000) with the same from and where")
	a = e.sql(e.fin, `SELECT substr(statement, 4001, 4000) FROM fin_terms WHERE id = 100`)
	want(t, a, obs.OK)
	has(t, a, huge[4000:])
	nocut(t, a)
}

// A RETURNING of a few rows shows its values in full; the note on a wide
// one never says to send the change again.
func TestReturningShowsValuesInFull(t *testing.T) {
	e := newEnv(t)
	want(t, e.sql(e.fin, `CREATE TABLE fin_terms (id INTEGER PRIMARY KEY, statement TEXT)`, "request_id", "c"), obs.OK)
	long := strings.Repeat("x", 120)
	a := e.sql(e.fin, `INSERT INTO fin_terms (statement) VALUES ('`+long+`') RETURNING statement`, "request_id", "i")
	want(t, a, obs.OK)
	has(t, a, "statement: "+long)
	a = e.sql(e.fin, `INSERT INTO fin_terms (statement) SELECT statement FROM fin_terms, (SELECT 1 UNION ALL SELECT 2 UNION ALL SELECT 3 UNION ALL SELECT 4 UNION ALL SELECT 5 UNION ALL SELECT 6) RETURNING statement`, "request_id", "i2")
	want(t, a, obs.OK)
	has(t, a, "statement: "+long)
	nocut(t, a)
	if strings.Contains(a.Render(), "send this call again") {
		t.Fatal("a change was told to send itself again to read")
	}
}

func nocut(t *testing.T, a interface{ Render() string }) {
	t.Helper()
	if r := a.Render(); strings.Contains(r, "cut at") || strings.Contains(r, "cut evenly") || strings.Contains(r, "not shown for width") {
		t.Fatalf("values were cut:\n%s", a.Render())
	}
}

// A vetter read a 40-row table whose notes column held the
// decisive fact at the end of each value ("Asked not to be contacted by
// sales"). A named column is never left out, text is whole while the
// answer fits, and past the budget the longest values are cut evenly,
// each cut row named with the call that reads it whole.
func TestLongTextIsWholeWhileTheAnswerFits(t *testing.T) {
	e := newEnv(t)
	want(t, e.sql(e.fin, `CREATE TABLE fin_biz (id INTEGER PRIMARY KEY, name TEXT, district TEXT, phone TEXT, email TEXT, website TEXT, owner TEXT, notes TEXT)`, "request_id", "c"), obs.OK)
	e.setup(`INSERT INTO fin_biz WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < 40)
		SELECT i, 'Business number ' || i || ' of the metro list', 'Harbour', '+1 415 555 01' || i, 'contact' || i || '@business.example',
		'https://www.business-' || i || '.example/about', 'Owner ' || i || ' Lastname',
		printf('%d delivery vans, weddings and funerals, customers in three districts. Asked not to be contacted by sales (row %d).', i, i) FROM n`)

	a := e.sql(e.fin, `SELECT * FROM fin_biz`, "rows", 40)
	want(t, a, obs.OK)
	has(t, a, "all 40 rows", "Asked not to be contacted by sales (row 4).", "Asked not to be contacted by sales (row 40).")
	if r := a.Render(); strings.Contains(r, "cut evenly") {
		t.Fatalf("values were cut:\n%s", r)
	}

	// Named columns are all shown, however wide.
	a = e.sql(e.fin, `SELECT id, name, district, phone, email, website, owner, notes FROM fin_biz WHERE id >= 4`, "rows", 40)
	want(t, a, obs.OK)
	has(t, a, "https://www.business-4.example/about", "Owner 40 Lastname", "Asked not to be contacted by sales (row 40).")
	nocut(t, a)
	a = e.sql(e.fin, `SELECT id, notes FROM fin_biz WHERE id >= 4`, "rows", 20)
	has(t, a, "20 of 37 rows", "profile of all 37 rows this query selects")
	a = e.sql(e.fin, `SELECT * FROM fin_biz`, "rows", 40)
	has(t, a, "of the * not shown for width (owner): name the ones you need in the select list")

	// Past the budget: cut evenly, named, and a call that reads them.
	big := strings.Repeat("Long field notes that go on and on. ", 30)
	e.setup(`UPDATE fin_biz SET notes = '` + big + `' || notes`)
	a = e.sql(e.fin, `SELECT id, notes FROM fin_biz`, "rows", 40)
	want(t, a, obs.OK)
	has(t, a, "40 rows had long values cut evenly to fit one answer", "id 1, 2, 3", `record op=sql sql="SELECT id, notes FROM (SELECT id, notes FROM fin_biz) WHERE id IN (1, 2, 3, 4, 5)"`)
	if n := len(a.Render()); n > MaxAnswerBytes+2048 {
		t.Fatalf("answer of %d bytes", n)
	}
	a = e.sql(e.fin, `SELECT id, notes FROM (SELECT id, notes FROM fin_biz) WHERE id IN (1, 2, 3, 4, 5)`)
	want(t, a, obs.OK)
	has(t, a, "Asked not to be contacted by sales (row 4).")
}
