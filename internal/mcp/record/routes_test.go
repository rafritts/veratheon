package record

import (
	"context"
	"fmt"
	"io"
	"regexp"
	"runtime"
	"runtime/debug"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rafritts/veratheon/internal/blobs/memblobs"
	"github.com/rafritts/veratheon/internal/mcp/answer"
	"github.com/rafritts/veratheon/internal/mcp/verb"
	"github.com/rafritts/veratheon/internal/mcp/verb/verbtest"
	"github.com/rafritts/veratheon/internal/obs"
)

var (
	signedURL = regexp.MustCompile(`/object/[^\s']+|/upload/[^\s']+|u[0-9a-f]{24}|export-[0-9a-f]{24}`)
	clockTime = regexp.MustCompile(`\d{4}-\d\d-\d\d \d\d:\d\d UTC`)
)

// scrubFiles takes out what differs between runs: addresses, upload ids
// and when an address lapses.
func scrubFiles(a answer.Answer) answer.Answer {
	s := signedURL.ReplaceAllString(a.Render(), "<ADDRESS>")
	return answer.Answer{Body: clockTime.ReplaceAllString(s, "<CLOCK>")}
}

// exported reads back the newest export's bytes.
func (e *env) exported(b *memblobs.Store) []byte {
	e.t.Helper()
	key := e.query(`SELECT blob_key FROM v_exports ORDER BY id DESC LIMIT 1`)[0][0].(string)
	rc, _, err := b.Get(context.Background(), key)
	if err != nil {
		e.t.Fatal(err)
	}
	defer rc.Close()
	data, _ := io.ReadAll(rc)
	return data
}

func TestExportThenLoadIntoANewTable(t *testing.T) {
	for _, format := range []string{"csv", "json"} {
		t.Run(format, func(t *testing.T) {
			e := newEnv(t)
			b := e.withFiles()
			e.ok(e.sql(e.tyrant, `CREATE TABLE fin_src (id INTEGER PRIMARY KEY, name TEXT, amount REAL, raw BLOB, note TEXT)`, "request_id", "c"))
			e.setup(`INSERT INTO fin_src WITH RECURSIVE k(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM k WHERE i < 1500)
				SELECT i, 'name, "quoted" ' || i, i * 1.5, CASE i % 7 WHEN 0 THEN x'00ff' END, CASE i % 3 WHEN 0 THEN NULL ELSE 'line one
line two' END FROM k`)
			// A large select offers export.
			has(t, e.sql(e.tyrant, `SELECT * FROM fin_src`), `record op=export sql="SELECT * FROM fin_src"`)
			ex := e.ok(e.do(e.a, e.tyrant, "export", verb.Args{"sql": "SELECT * FROM fin_src", "format": format}))
			if format == "csv" {
				golden(t, "export", scrubFiles(ex))
			}
			has(t, ex, "exported 1,500 rows · 5 columns (id, name, amount, raw, note)")
			if n := e.one(`SELECT rows FROM v_exports WHERE reads = '["fin_src"]'`); n != 1500 {
				t.Fatalf("export recorded with %d rows", n)
			}
			data := e.exported(b)

			e.ok(e.sql(e.tyrant, `CREATE TABLE fin_dst (id INTEGER PRIMARY KEY, name TEXT, amount REAL, raw BLOB, note TEXT)`, "request_id", "d"))
			addr := e.ok(e.do(e.a, e.tyrant, "load", verb.Args{"table": "fin_dst", "size": len(data), "format": format}))
			file := e.upload(b, addr, data)
			dry := e.ok(e.do(e.a, e.tyrant, "load", verb.Args{"table": "fin_dst", "file": file, "dry_run": true}))
			has(t, dry, "dry run: nothing was loaded. All 1,500 rows")
			ld := e.ok(e.do(e.a, e.tyrant, "load", verb.Args{"table": "fin_dst", "file": file, "request_id": "l"}))
			if format == "csv" {
				golden(t, "load", scrubFiles(ld))
			}
			has(t, ld, "fin_dst: 1,500 added", "record op=undo change=")
			if n := e.one(`SELECT count(*) FROM fin_src s JOIN fin_dst d ON d.id = s.id AND d.name = s.name AND d.amount = s.amount
				AND d.raw IS s.raw AND d.note IS s.note AND typeof(d.raw) = typeof(s.raw)`); n != 1500 {
				t.Fatalf("%d rows came back identical", n)
			}
			if n := e.one(`SELECT count(*) FROM v_row_changes r JOIN v_sql_writes w ON w.id = r.change_id WHERE w.kind = 'load' AND r.tbl = 'fin_dst'`); n != 1500 {
				t.Fatalf("%d rows in history", n)
			}
			// The upload is removed once the load is kept.
			if strings.Contains(strings.Join(b.Keys(), " "), file) {
				t.Fatal("the upload was not removed")
			}
		})
	}
}

func TestALoadOfBadRowsChangesNothing(t *testing.T) {
	e := newEnv(t)
	b := e.withFiles()
	e.ok(e.sql(e.tyrant, `CREATE TABLE fin_t (id INTEGER PRIMARY KEY, name TEXT NOT NULL, amount REAL, n INT)`, "request_id", "c"))
	for _, c := range []struct {
		name, file, want string
		golden           bool
	}{
		{"bad rows", "id,name,amount,n\n1,a,1.5,1\n2,,2,2\n3,c,lots,3\n4,d,4,4.5x\n1,dup,1,1\n", "Nothing was loaded: 4 of the file's 5 rows cannot go into fin_t", true},
		{"malformed CSV", "id,name\n1,\"unclosed\n", "The file cannot be read", false},
		{"too many fields", "id,name\n1,a,extra\n", "has 3 fields, but the header names 2", false},
		{"unknown column", "id,nme\n1,a\n", `The file has a column "nme", which fin_t does not have`, false},
		{"not json", "[{\"id\": 1, \"name\": ", "The file cannot be read", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			addr := e.ok(e.do(e.a, e.tyrant, "load", verb.Args{"table": "fin_t", "size": len(c.file)}))
			file := e.upload(b, addr, []byte(c.file))
			r := e.do(e.a, e.tyrant, "load", verb.Args{"table": "fin_t", "file": file, "request_id": c.name})
			want(t, r, obs.BadRequest)
			has(t, r, c.want)
			if c.golden {
				golden(t, "load_refused", scrubFiles(r))
				has(t, r, "row 2 (line 3 of the file): NOT NULL constraint failed: fin_t.name", `row 3 (line 4 of the file): amount wants a number, got "lots"`,
					`row 4 (line 5 of the file): n wants a whole number, got "4.5x"`, "row 5 (line 6 of the file): UNIQUE constraint failed: fin_t.id", "2 of them type mismatches")
			}
			if n := e.one(`SELECT count(*) FROM fin_t`); n != 0 {
				t.Fatalf("%d rows loaded", n)
			}
		})
	}
}

// A foreign key refusal names the column, the value and the parent table,
// for a load, a statement and a SQL file alike.
func TestAForeignKeyRefusalNamesTheValue(t *testing.T) {
	e := newEnv(t)
	b := e.withFiles()
	e.ok(e.sql(e.tyrant, `CREATE TABLE fin_customers (id INTEGER PRIMARY KEY, name TEXT)`, "request_id", "c1"))
	e.ok(e.sql(e.tyrant, `CREATE TABLE fin_tickets (id INTEGER PRIMARY KEY, customer_id INTEGER REFERENCES fin_customers(id), note TEXT)`, "request_id", "c2"))
	e.ok(e.sql(e.tyrant, `INSERT INTO fin_customers (id, name) VALUES (1, 'a'), (2, 'b')`, "request_id", "c3"))

	var file strings.Builder
	file.WriteString("id,customer_id,note\n")
	for i := 1; i <= 30; i++ {
		c := 1 + i%2
		if i > 10 {
			c = 400 + i
		}
		fmt.Fprintf(&file, "%d,%d,\"n %d\"\n", i, c, i)
	}
	file.WriteString("31,,\"no customer\"\n")
	addr := e.ok(e.do(e.a, e.tyrant, "load", verb.Args{"table": "fin_tickets", "size": file.Len()}))
	id := e.upload(b, addr, []byte(file.String()))
	r := e.do(e.a, e.tyrant, "load", verb.Args{"table": "fin_tickets", "file": id, "request_id": "l1"})
	want(t, r, obs.BadRequest)
	has(t, r, "20 of the file's 31 rows cannot go into fin_tickets",
		"rows refused: 20 (20 pointing at a row that is not there), the first 5:",
		"row 11 (line 12 of the file): customer_id 411 has no row in fin_customers",
		"fin_tickets.customer_id values with no row in fin_customers: 411, 412, 413, 414, 415, 416, 417, 418, 419, 420 (20 distinct; the first 10 shown)",
		"load the parent table's rows first", "Row N is the Nth row of data")

	r = e.sql(e.tyrant, `INSERT INTO fin_tickets (customer_id, note) VALUES (7, 'x'), (9, 'y')`, "request_id", "s1")
	want(t, r, obs.BadRequest)
	has(t, r, "FOREIGN KEY constraint failed", "fin_tickets.customer_id values with no row in fin_customers: 7, 9 (2 distinct values)")

	e.ok(e.sql(e.tyrant, `INSERT INTO fin_tickets (customer_id, note) VALUES (2, 'x')`, "request_id", "s2"))
	r = e.sql(e.tyrant, `DELETE FROM fin_customers WHERE id = 2`, "request_id", "s3")
	want(t, r, obs.BadRequest)
	has(t, r, "fin_tickets.customer_id values with no row in fin_customers: 2 (1 distinct value)", "cannot be removed while they do")

	bad := "INSERT INTO fin_customers (id) VALUES (5);\nUPDATE fin_tickets SET customer_id = 6;\n"
	addr = e.ok(e.do(e.a, e.tyrant, "sql", verb.Args{"size": len(bad)}))
	id = e.upload(b, addr, []byte(bad))
	r = e.do(e.a, e.tyrant, "sql", verb.Args{"file": id, "request_id": "f1"})
	want(t, r, obs.BadRequest)
	has(t, r, "statement 2 of the file", "fin_tickets.customer_id values with no row in fin_customers: 6 (1 distinct value)")
	if n := e.one(`SELECT count(*) FROM fin_tickets WHERE customer_id = 2`); n != 1 {
		t.Fatalf("the probe left a change behind: %d", n)
	}
	if n := e.one(`SELECT count(*) FROM fin_customers`); n != 2 {
		t.Fatalf("the probe left a change behind: %d customers", n)
	}
}

func TestASQLFileRunsAsOneTransaction(t *testing.T) {
	e := newEnv(t)
	b := e.withFiles()
	var file strings.Builder
	file.WriteString("BEGIN TRANSACTION;\nCREATE TABLE fin_f (id INTEGER PRIMARY KEY, v TEXT);\n")
	for i := 0; i < 3000; i++ {
		file.WriteString("INSERT INTO fin_f (v) VALUES ('semi;colon -- not a comment " + strings.Repeat("x", i%50) + "');\n")
	}
	file.WriteString("/* a comment; with a semicolon */ UPDATE fin_f SET v = 'z' WHERE id = 1;\nCOMMIT;\n")
	addr := e.ok(e.do(e.a, e.tyrant, "sql", verb.Args{"size": file.Len()}))
	id := e.upload(b, addr, []byte(file.String()))
	a := e.ok(e.do(e.a, e.tyrant, "sql", verb.Args{"file": id, "request_id": "f"}))
	has(t, a, "file "+id+": 3,002 statements, applied as one", "fin_f: 1 updated, 3,000 added", "record op=undo change=")
	if n := e.one(`SELECT count(*) FROM fin_f WHERE v LIKE 'semi;colon%'`); n != 2999 {
		t.Fatalf("%d rows", n)
	}
	if n := e.one(`SELECT count(*) FROM v_sql_writes WHERE kind = 'file' AND statement LIKE '%(2 BEGIN or COMMITs skipped)'`); n != 1 {
		t.Fatal("the file is not recorded as one change")
	}

	// A failing statement anywhere changes nothing.
	bad := "INSERT INTO fin_f (v) VALUES ('a');\nINSERT INTO fin_f (id, v) VALUES (1, 'dup');\n"
	addr = e.ok(e.do(e.a, e.tyrant, "sql", verb.Args{"size": len(bad)}))
	id = e.upload(b, addr, []byte(bad))
	r := e.do(e.a, e.tyrant, "sql", verb.Args{"file": id, "request_id": "g"})
	want(t, r, obs.BadRequest)
	has(t, r, "statement 2 of the file", "None of the statements were applied")
	if n := e.one(`SELECT count(*) FROM fin_f`); n != 3000 {
		t.Fatalf("%d rows after a failed file", n)
	}
	// A risky statement in a file is previewed and confirmed like any.
	risky := "DELETE FROM fin_f;"
	addr = e.ok(e.do(e.a, e.tyrant, "sql", verb.Args{"size": len(risky)}))
	id = e.upload(b, addr, []byte(risky))
	r = e.do(e.a, e.tyrant, "sql", verb.Args{"file": id, "request_id": "h"})
	want(t, r, obs.NeedsConfirm)
	has(t, r, "statement 1 of the file (DELETE) has no WHERE", "record op=sql file="+id+" confirm=")
	e.ok(e.do(e.a, e.tyrant, "sql", verb.Args{"file": id, "request_id": "h2", "confirm": codeOf(t, r)}))
	if n := e.one(`SELECT count(*) FROM fin_f`); n != 0 {
		t.Fatalf("%d rows after the confirmed delete", n)
	}
}

func TestTheFileRoutesNeedBlobStorage(t *testing.T) {
	e := newEnv(t)
	leads(e, 2)
	r := e.do(e.a, e.tyrant, "export", verb.Args{"sql": "SELECT * FROM fin_leads"})
	want(t, r, obs.BadRequest)
	has(t, r, "Files cannot be sent or fetched through this door")
}

// discarding is blob storage that keeps no bytes, so an export's memory
// can be measured without the fake store holding the file.
type discarding struct {
	*memblobs.Store
	put   atomic.Int64
	onPut func()
}

func (d *discarding) Put(ctx context.Context, key string, r io.Reader, size int64, typ string) error {
	if d.onPut != nil {
		d.onPut()
	}
	n, err := io.Copy(io.Discard, r)
	d.put.Store(n)
	if err != nil || n != size {
		return obs.E(obs.Internal, "short put", err)
	}
	return nil
}

func TestExportStreamsWithoutHoldingTheResult(t *testing.T) {
	e := newEnv(t)
	d := &discarding{Store: memblobs.New()}
	e.verb = NewWithFiles(verbtest.ConfirmKey, d)
	e.ok(e.sql(e.tyrant, `CREATE TABLE fin_big (id INTEGER PRIMARY KEY, a TEXT, b TEXT)`, "request_id", "c"))
	e.setup(`INSERT INTO fin_big WITH RECURSIVE k(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM k WHERE i < 200000)
		SELECT i, printf('%0150d', i), printf('%0150d', i * 7) FROM k`)
	// Collect garbage early, so the heap measured is what is held, not what
	// is waiting to be collected.
	defer debug.SetGCPercent(debug.SetGCPercent(5))
	runtime.GC()
	var base runtime.MemStats
	runtime.ReadMemStats(&base)
	var peak atomic.Uint64
	stop := make(chan struct{})
	// The export has streamed the whole result by the time it stores the
	// file; after that the checkout uploads the workspace file itself,
	// which the fake object store holds in memory and is not the export's.
	var once sync.Once
	d.onPut = func() { once.Do(func() { close(stop) }) }
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		var m runtime.MemStats
		for {
			select {
			case <-stop:
				return
			case <-time.After(5 * time.Millisecond):
				runtime.ReadMemStats(&m)
				if m.HeapAlloc > peak.Load() {
					peak.Store(m.HeapAlloc)
				}
			}
		}
	}()
	a := e.ok(e.do(e.a, e.tyrant, "export", verb.Args{"sql": "SELECT * FROM fin_big"}))
	wg.Wait()
	has(t, a, "exported 200,000 rows")
	size := d.put.Load()
	grew := int64(peak.Load()) - int64(base.HeapAlloc)
	const bound = 40 << 20
	if size < 50<<20 || grew > bound {
		t.Fatalf("export of %d bytes grew the heap by %d bytes (bound %d)", size, grew, bound)
	}
}
