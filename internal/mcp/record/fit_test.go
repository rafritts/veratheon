package record

import (
	"strings"
	"testing"

	"github.com/rafritts/veratheon/internal/obs"
)

// metro is a table of the size bots meet in a working team: 40
// businesses, eight columns, a notes column long enough to be shown under
// each row.
func metro(t *testing.T, e *env, rows int) {
	t.Helper()
	want(t, e.sql(e.tyrant, `CREATE TABLE fin_biz (id INTEGER PRIMARY KEY, name TEXT, district TEXT, employees INTEGER, phone TEXT, email TEXT, website TEXT, notes TEXT)`, "request_id", "c"), obs.OK)
	e.setup(`INSERT INTO fin_biz WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < ` + itoa(rows) + `)
		SELECT i, 'Business number ' || i, CASE WHEN i % 3 = 0 THEN 'Northgate' ELSE 'Harbour' END, i % 12,
		CASE WHEN i % 3 = 0 THEN '+1 415 555 01' || i END, 'contact' || i || '@business.example',
		'https://www.business-' || i || '.example/about',
		printf('%d delivery vans, weddings and funerals, customers in three districts. Asked not to be contacted by sales (row %d).', i, i) FROM n`)
}

// Three bots sent SELECT * of a 40-row table and got "20 of
// 40 rows"; one nearly missed that the other rows existed. A result that
// fits one answer comes whole when rows= is not sent.
func TestASelectThatFitsComesWhole(t *testing.T) {
	e := newEnv(t)
	metro(t, e, 40)
	a := e.sql(e.tyrant, `SELECT * FROM fin_biz`)
	want(t, a, obs.OK)
	has(t, a, "all 40 rows · from fin_biz", "(row 1).", "(row 40).")
	nocut(t, a)
	if strings.Contains(a.Render(), "profile of") {
		t.Fatalf("a whole result carries a profile:\n%s", a.Render())
	}
}

// Long text under each row is cut, evenly and said, before any row is.
func TestLongTextIsCutBeforeRows(t *testing.T) {
	e := newEnv(t)
	metro(t, e, 40)
	e.setup(`UPDATE fin_biz SET notes = '` + strings.Repeat("Long field notes that go on and on. ", 30) + `' || notes`)
	a := e.sql(e.tyrant, `SELECT * FROM fin_biz`)
	want(t, a, obs.OK)
	has(t, a, "all 40 rows · from fin_biz", "40 rows had long values cut evenly to fit one answer")
}

// When rows are left out, the first line says so and gives the call that
// reads the rest.
func TestRowsLeftOutAreNamedInTheFirstLine(t *testing.T) {
	e := newEnv(t)
	metro(t, e, 40)
	a := e.sql(e.tyrant, `SELECT * FROM fin_biz`, "rows", 20)
	want(t, a, obs.OK)
	first, _, _ := strings.Cut(a.Render(), "\n")
	if want := `20 of 40 rows · from fin_biz · the rest with record op=sql sql="SELECT * FROM fin_biz LIMIT 20 OFFSET 20"`; first != want {
		t.Fatalf("first line:\n%s\nwant:\n%s", first, want)
	}

	// Past the budget even with text cut, fewer rows are shown, and the
	// next call asks for as many as fit.
	e.setup(`UPDATE fin_biz SET website = '` + strings.Repeat("w", 400) + `', email = '` + strings.Repeat("e", 400) + `'`)
	e.setup(`INSERT INTO fin_biz SELECT id + 40, name, district, employees, phone, email, website, notes FROM fin_biz`,
		`INSERT INTO fin_biz SELECT id + 80, name, district, employees, phone, email, website, notes FROM fin_biz`)
	a = e.sql(e.tyrant, `SELECT * FROM fin_biz`)
	want(t, a, obs.OK)
	first, _, _ = strings.Cut(a.Render(), "\n")
	shown, rest, ok := strings.Cut(first, " of 160 rows · from fin_biz · the next ")
	if !ok || !strings.HasPrefix(rest, shown+" with record op=sql") || !strings.HasSuffix(rest, ` LIMIT `+shown+` OFFSET `+shown+`"`) {
		t.Fatalf("first line: %s", first)
	}
	has(t, a, "only "+shown+" rows fit in one answer")
}

// The profile is over the rows the query selects, where and all, and says
// so: the sweeper read a whole-table count of empty phones as being about
// its filtered rows.
func TestTheProfileIsOfTheQuerysRows(t *testing.T) {
	e := newEnv(t)
	metro(t, e, 300)
	// 200 Harbour rows, none with a phone; 100 Northgate rows, all with one.
	a := e.sql(e.tyrant, `SELECT id, district, phone FROM fin_biz WHERE district = 'Harbour'`, "rows", 20)
	want(t, a, obs.OK)
	has(t, a, "20 of 200 rows", "profile of all 200 rows this query selects, not only those shown", "phone     all empty")
	a = e.sql(e.tyrant, `SELECT id, district, phone FROM fin_biz WHERE id <= 210`)
	want(t, a, obs.OK)
	has(t, a, "20 of 210 rows", "the next 20 with", "profile of all 210 rows this query selects", "70 distinct · 140 empty")
}
