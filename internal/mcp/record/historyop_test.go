package record

import (
	"fmt"
	"strings"
	"testing"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

func TestHistoryOfATableAndOfARow(t *testing.T) {
	e := newEnv(t)
	e.setup(`INSERT INTO v_grants (principal_id, level, on_kind, target, made_at) VALUES ('p_sales-bot', 'write', 'area', 'finance', '2026-11-26T09:00:00.000Z')`)
	e.ok(e.sql(e.fin, `CREATE TABLE fin_leads (id INTEGER PRIMARY KEY, name TEXT, status TEXT, note TEXT)`, "request_id", "c"))
	e.clock.Advance(60e9)
	e.ok(e.sql(e.fin, `INSERT INTO fin_leads VALUES (1, 'Ada', 'open', NULL), (2, 'Bo', 'open', NULL)`, "request_id", "i"))
	e.clock.Advance(60e9)
	long := strings.Repeat("a very long note ", 20)
	e.ok(e.sql(e.sales, `UPDATE fin_leads SET status = 'won', note = '`+long+`' WHERE id = 1`, "request_id", "s", "why", "they signed"))
	e.clock.Advance(60e9)
	e.ok(e.sql(e.fin, `ALTER TABLE fin_leads ADD COLUMN owner TEXT`, "request_id", "a"))
	e.clock.Advance(60e9)

	h := e.ok(e.do(e.a, e.fin, "history", verb.Args{"table": "fin_leads"}))
	golden(t, "history_table", h)
	has(t, h, "2 changes of shape", "2 changes to rows", "UPDATE fin_leads SET status = ?, note = ? WHERE id = ?", "1 updated")
	if strings.Contains(h.Render(), "Ada") || strings.Contains(h.Render(), "very long") {
		t.Fatal("history repeats values from the statements")
	}

	row := e.ok(e.do(e.a, e.fin, "history", verb.Args{"table": "fin_leads", "row": "1"}))
	golden(t, "history_row", row)
	has(t, row, `status "open" → "won"`, "added: id=1, name=\"Ada\"", "long values are cut", "sales-bot", `why: "they signed"`)

	by := e.ok(e.do(e.a, e.fin, "history", verb.Args{"table": "fin_leads", "by": "@sales-bot"}))
	has(t, by, "by sales-bot", "1 change to rows")
	since := e.ok(e.do(e.a, e.fin, "history", verb.Args{"table": "fin_leads", "since": "2026-11-26T09:02:30Z", "row": "1"}))
	has(t, since, "0 changes")
	_ = since
	want(t, e.do(e.a, e.fin, "history", verb.Args{"table": "fin_leads", "by": "@nobody"}), obs.NotFound)
	want(t, e.do(e.a, e.fin, "history", verb.Args{"table": "hr_pay"}), obs.NotFound)
}

func TestHistoryPagesHaveExactTotalsAndStayInBudget(t *testing.T) {
	e := newEnv(t)
	e.ok(e.sql(e.fin, `CREATE TABLE fin_n (id INTEGER PRIMARY KEY, v TEXT)`, "request_id", "c"))
	big := strings.Repeat("x", 3000)
	for i := 0; i < 25; i++ {
		e.ok(e.sql(e.fin, fmt.Sprintf(`INSERT INTO fin_n VALUES (%d, '%s'); UPDATE fin_n SET v = v || 'y' WHERE id = 1`, i+1, big), "request_id", fmt.Sprintf("i%d", i)))
	}
	h := e.ok(e.do(e.a, e.fin, "history", verb.Args{"table": "fin_n"}))
	has(t, h, "25 changes to rows", "1–10 of 25", "record op=history table=fin_n page=2")
	p3 := e.ok(e.do(e.a, e.fin, "history", verb.Args{"table": "fin_n", "page": 3}))
	has(t, p3, "21–25 of 25")
	row := e.ok(e.do(e.a, e.fin, "history", verb.Args{"table": "fin_n", "row": "1"}))
	has(t, row, "26 changes", "1–10 of 26", "long values are cut")
	if len(row.Render()) > 6000 {
		t.Fatalf("row history is %d bytes", len(row.Render()))
	}
}

func TestHistoryOfACompositeKey(t *testing.T) {
	e := newEnv(t)
	e.ok(e.sql(e.fin, `CREATE TABLE fin_w (region TEXT, year INT, total REAL, PRIMARY KEY (region, year)) WITHOUT ROWID`, "request_id", "c"))
	e.ok(e.sql(e.fin, `INSERT INTO fin_w VALUES ('north', 2025, 1.5)`, "request_id", "i"))
	e.ok(e.sql(e.fin, `UPDATE fin_w SET year = 2026 WHERE region = 'north'`, "request_id", "u"))
	e.ok(e.sql(e.fin, `UPDATE fin_w SET total = 3 WHERE region = 'north'`, "request_id", "v"))
	r := e.ok(e.do(e.a, e.fin, "history", verb.Args{"table": "fin_w", "row": "region=north,year=2026"}))
	has(t, r, "2 changes", "year 2025 → 2026", "total 1.5 → 3")
	want(t, e.do(e.a, e.fin, "history", verb.Args{"table": "fin_w", "row": "north"}), obs.BadRequest)
}
