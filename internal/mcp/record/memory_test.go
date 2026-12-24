package record

import (
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/rafritts/veratheon/internal/mcp/verb"
	"github.com/rafritts/veratheon/internal/obs"
	"github.com/rafritts/veratheon/internal/sqlite"
)

// One statement must not be able to take the machine's memory: a value is
// held to limits.ValueBytes, SQLite's heap to sqlite.HeapBytes, and a
// row copied out of SQLite to rowBytes. Each is refused quickly, in the
// service's words, and the connection works afterwards. (Found in the
// pre-launch security review: the first statement here took a process to
// 458 MB.)
func TestOneStatementCannotTakeTheMachinesMemory(t *testing.T) {
	e := newEnv(t)
	leads(e, 3)
	cases := []struct {
		name, sql string
		says      string
		heap      int64 // the most SQLite may hold while it runs
	}{
		{"the reported statement", `SELECT length(hex(randomblob(150000000)))`, "longer than 4 MB", 16 << 20},
		{"a huge zeroblob", `SELECT length(zeroblob(1000000000))`, "longer than 4 MB", 16 << 20},
		{"printf padding", `SELECT length(printf('%.*c', 100000000, 'x'))`, "longer than 4 MB", 16 << 20},
		{"replace growing a value", `SELECT length(replace(hex(zeroblob(1000000)), '0', '0000000000'))`, "longer than 4 MB", 32 << 20},
		{"group_concat", `WITH RECURSIVE c(x) AS (SELECT 1 UNION ALL SELECT x + 1 FROM c LIMIT 100) SELECT length(group_concat(hex(zeroblob(100000)))) FROM c`, "longer than 4 MB", 32 << 20},
		{"a sort held in memory", `WITH RECURSIVE c(x) AS (SELECT 1 UNION ALL SELECT x + 1 FROM c LIMIT 400) SELECT length(b) FROM (SELECT zeroblob(3000000) AS b FROM c ORDER BY random())`, "more memory than SQL may use", sqlite.HeapBytes + 8<<20},
		{"a row too wide to copy out", `SELECT zeroblob(4000000), zeroblob(4000000), zeroblob(4000000), zeroblob(4000000), zeroblob(4000000)`, "longer than 16 MB", sqlite.HeapBytes},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var before runtime.MemStats
			runtime.ReadMemStats(&before)
			sqlite.HeapHighwater(true)
			began := time.Now()
			a := e.sql(e.tyrant, c.sql)
			took := time.Since(began)
			var after runtime.MemStats
			runtime.ReadMemStats(&after)
			want(t, a, obs.TooLarge)
			has(t, a, c.says, "Nothing was changed.", "fix:")
			if strings.Contains(a.Render(), "(18)") || strings.Contains(a.Render(), "(7)") || strings.Contains(a.Render(), "SQLite could not") {
				t.Fatalf("SQLite's own words reached the bot:\n%s", a.Render())
			}
			if took > 4*time.Second {
				t.Fatalf("took %s", took)
			}
			if hw := sqlite.HeapHighwater(false); hw > c.heap {
				t.Fatalf("SQLite held %d MB, want at most %d MB", hw>>20, c.heap>>20)
			}
			if got := after.TotalAlloc - before.TotalAlloc; got > 96<<20 {
				t.Fatalf("Go allocated %d MB for one refused statement", got>>20)
			}
		})
	}
	// A change is refused the same way, and nothing of it is kept.
	a := e.sql(e.tyrant, `INSERT INTO fin_leads (name) VALUES ('ok'); UPDATE fin_leads SET name = zeroblob(5000000) WHERE id = 1`, "request_id", "big")
	want(t, a, obs.TooLarge)
	has(t, a, "Statement 2 of 2 built or read a value longer than 4 MB", "None of the statements were applied")
	if n := e.one(`SELECT count(*) FROM fin_leads`); n != 3 {
		t.Fatalf("%d rows after a refused group", n)
	}
	want(t, e.sql(e.tyrant, `SELECT count(*) FROM fin_leads`), obs.OK)
}

// Large values that are legitimate still work: a value near the limit is
// written, changed (its row history holds the old and the new value,
// together past the limit, which binds only the bot's statements) and read,
// and a statement of the longest length that inserts as many rows as it
// can compiles within the most instructions.
func TestLargeLegitimateValuesStillWork(t *testing.T) {
	e := newEnv(t)
	want(t, e.sql(e.tyrant, `CREATE TABLE fin_doc (id INTEGER PRIMARY KEY, body TEXT)`, "request_id", "c"), obs.OK)
	want(t, e.sql(e.tyrant, `INSERT INTO fin_doc (id, body) VALUES (1, printf('%.*c', 3000000, 'x'))`, "request_id", "i"), obs.OK)
	want(t, e.sql(e.tyrant, `UPDATE fin_doc SET body = printf('%.*c', 3500000, 'y') WHERE id = 1`, "request_id", "u"), obs.OK)
	if n := e.one(`SELECT max(length(old_values) + length(new_values)) FROM v_row_changes`); n < 6000000 {
		t.Fatalf("row history holds %d bytes of the change, want both values", n)
	}
	a := e.sql(e.tyrant, `SELECT length(body), substr(body, 1, 10) FROM fin_doc`)
	want(t, a, obs.OK)
	has(t, a, "3500000", "yyyyyyyyyy")

	var b strings.Builder
	b.WriteString("SELECT count(*) FROM (VALUES ")
	rows := 0
	for b.Len() < sqlite.MaxStatementBytes-20 {
		if rows > 0 {
			b.WriteByte(',')
		}
		b.WriteString("(1,2,3,4,5)")
		rows++
	}
	b.WriteString(")")
	a = e.sql(e.tyrant, b.String())
	want(t, a, obs.OK)
	has(t, a, "count(*): "+strconv.Itoa(rows))
}

// An export stops at export_bytes and makes no file, so one export cannot
// fill the machine's disk.
func TestAnExportStopsAtItsSize(t *testing.T) {
	old := exportLimit
	exportLimit = 1 << 20
	t.Cleanup(func() { exportLimit = old })
	e := newEnv(t)
	e.withFiles()
	q := `WITH RECURSIVE c(x) AS (SELECT 1 UNION ALL SELECT x + 1 FROM c) SELECT x, hex(zeroblob(100000)) FROM c`
	a := e.do(e.a, e.tyrant, "export", verb.Args{"sql": q, "format": "csv"})
	want(t, a, obs.TooLarge)
	has(t, a, "The export passed 1 MB, the most one export file may be", "No file was made.", "fix:")
	if n := e.one(`SELECT count(*) FROM v_exports`); n != 0 {
		t.Fatalf("%d exports recorded", n)
	}
}
