package record

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/rafritts/veratheon/internal/mcp/answer"
	"github.com/rafritts/veratheon/internal/mcp/verb/verbtest"
	"github.com/rafritts/veratheon/internal/obs"
	"github.com/rafritts/veratheon/internal/workspace"
)

// runaway never ends: rows come one after another forever. sorted never
// ends either, but without producing a first row. (It counts rather than
// sorts: a sort of endless rows fills the bots' share of SQLite's memory
// before the time limit, and is refused for memory instead.)
const (
	runaway = `WITH RECURSIVE r(x) AS (SELECT 1 UNION ALL SELECT x + 1 FROM r) SELECT x FROM r`
	sorted  = `WITH RECURSIVE r(x) AS (SELECT 1 UNION ALL SELECT x + 1 FROM r) SELECT count(*) FROM r`
)

func shortLimit(t *testing.T) {
	old := callLimit
	callLimit = 300 * time.Millisecond
	t.Cleanup(func() { callLimit = old })
}

func TestTheTimeLimitStopsARunawayRead(t *testing.T) {
	shortLimit(t)
	e := newEnv(t)
	leads(e, 3)
	began := time.Now()
	a := e.sql(e.tyrant, runaway)
	want(t, a, obs.Timeout)
	want(t, e.sql(e.tyrant, sorted), obs.Timeout)
	want(t, e.sql(e.tyrant, `SELECT count(*) FROM (SELECT 1 UNION ALL SELECT 2) a, fin_leads b, fin_leads c, fin_leads d, fin_leads e, fin_leads f, fin_leads g, fin_leads h, fin_leads i, fin_leads j, fin_leads k, fin_leads l, fin_leads m, fin_leads n, fin_leads o, fin_leads p, fin_leads q, fin_leads r, fin_leads s, fin_leads t, fin_leads u, fin_leads v`), obs.Timeout)
	has(t, a, "ran past the time limit of 300ms", "Nothing was changed")
	if d := time.Since(began); d > 5*time.Second {
		t.Fatalf("took %s", d)
	}
	// The machine and its connections still work.
	want(t, e.sql(e.tyrant, `SELECT count(*) FROM fin_leads`), obs.OK)
}

func TestTheTimeLimitStopsARunawayWrite(t *testing.T) {
	shortLimit(t)
	e := newEnv(t)
	leads(e, 3)
	a := e.sql(e.tyrant, `INSERT INTO fin_leads (name) WITH RECURSIVE r(x) AS (SELECT 1 UNION ALL SELECT x + 1 FROM r) SELECT x FROM r`, "request_id", "w")
	want(t, a, obs.Timeout)
	if n := e.one(`SELECT count(*) FROM fin_leads`); n != 3 {
		t.Fatalf("%d rows after a stopped insert", n)
	}
	// A read that runs away inside a change is stopped without losing the
	// transaction, and the answer is the plain refusal.
	a = e.sql(e.tyrant, `UPDATE fin_leads SET name = 'x' WHERE id = 1; `+sorted, "request_id", "w2")
	want(t, a, obs.Timeout)
	has(t, a, "Statement 2 of 2 ran past the time limit")
	if n := e.one(`SELECT count(*) FROM fin_leads WHERE name = 'x'`); n != 0 {
		t.Fatal("part of a stopped group was applied")
	}
	want(t, e.sql(e.tyrant, `UPDATE fin_leads SET name = 'y' WHERE id = 1`, "request_id", "w3"), obs.OK)
}

func TestAStatementTakenForAReadNeverWrites(t *testing.T) {
	e := newEnv(t)
	leads(e, 3)
	// Build sends this down the write path. Run it on the read path, as a
	// classifier mistake would, and it must be refused before it runs.
	p := plan{text: `DELETE FROM fin_leads`, stmts: split(`DELETE FROM fin_leads`), rows: 20, expect: -1, read: true}
	op := workspace.Op{Run: func(ctx context.Context, tx *workspace.Tx) (answer.Answer, error) { return runRead(ctx, tx, p) }}
	a := e.a.svc.Do(context.Background(), workspace.Request{WorkspaceID: wsID, Credential: e.tyrant, Verb: "record", Op: "sql"}, op)
	want(t, a, obs.Internal)
	has(t, a, "was taken for a read, but it changes something")
	if n := e.one(`SELECT count(*) FROM fin_leads`); n != 3 {
		t.Fatal("a statement on the read path wrote")
	}
}

func TestStatementLengthCap(t *testing.T) {
	e := newEnv(t)
	a := e.sql(e.tyrant, "SELECT '"+strings.Repeat("x", 1<<20)+"'")
	want(t, a, obs.TooLarge)
}

func TestPathChoice(t *testing.T) {
	r := &records{key: verbtest.ConfirmKey}
	for q, mutates := range map[string]bool{
		`SELECT 1`:                                    false,
		"  -- a comment\n select * from t":            false,
		`VALUES (1)`:                                  false,
		`WITH x AS (SELECT 1) SELECT * FROM x`:        false,
		`WITH x AS (SELECT 1) DELETE FROM t`:          true,
		`WITH x AS (SELECT 1) INSERT INTO t SELECT 1`: true,
		`PRAGMA table_info(t)`:                        false,
		`PRAGMA foreign_keys = OFF`:                   true,
		`SELECT 1; DELETE FROM t`:                     true,
		`INSERT INTO t VALUES (1)`:                    true,
		`EXPLAIN SELECT 1`:                            true,
		`/* x */ UPDATE t SET a = 1`:                  true,
	} {
		w, err := r.buildSQL(map[string]any{"sql": q})
		if err != nil {
			t.Fatalf("%s: %v", q, err)
		}
		if w.Mutates != mutates {
			t.Errorf("%q: mutates %v, want %v", q, w.Mutates, mutates)
		}
	}
}
