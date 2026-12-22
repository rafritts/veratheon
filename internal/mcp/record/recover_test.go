package record

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
)

// recoverOp is library op=recover over the test's object store.
func (e *env) recover(args verb.Args) string {
	e.t.Helper()
	return e.library(RecoverOp(e.store), e.lib, args).Render()
}

// tableText is a table's rows in key order, as text.
func (e *env) tableText(table string) string {
	e.t.Helper()
	var b strings.Builder
	for _, r := range e.query(`SELECT * FROM "` + table + `" ORDER BY 1`) {
		for i, v := range r {
			if bs, ok := v.([]byte); ok {
				v = fmt.Sprintf("x'%x'", bs)
			}
			if i > 0 {
				b.WriteByte('|')
			}
			fmt.Fprint(&b, v)
		}
		b.WriteByte('\n')
	}
	return b.String()
}

func TestRecoverATableAsOfATime(t *testing.T) {
	e := newEnv(t)
	e.ok(e.sql(e.fin, `CREATE TABLE fin_leads (id INTEGER PRIMARY KEY, name TEXT, amount REAL)`, "request_id", "c"))
	e.ok(e.sql(e.fin, `INSERT INTO fin_leads VALUES (1, 'a', 1.5), (2, 'b', 2), (3, 'c', 3)`, "request_id", "i"))
	e.clock.Advance(time.Minute)
	e.ok(e.sql(e.fin, `UPDATE fin_leads SET amount = 10 WHERE id = 2`, "request_id", "u"))
	e.clock.Advance(time.Minute)
	then := e.clock.Now()
	saved := e.tableText("fin_leads") // the table at that moment
	e.clock.Advance(time.Minute)
	e.ok(e.sql(e.fin, `DELETE FROM fin_leads WHERE id = 1; INSERT INTO fin_leads VALUES (4, 'd', 4); UPDATE fin_leads SET name = 'B' WHERE id = 2`, "request_id", "x"))
	e.ok(e.sql(e.fin, `UPDATE fin_leads SET id = 30 WHERE id = 3`, "request_id", "y"))
	e.clock.Advance(time.Minute)
	now := e.tableText("fin_leads")

	at := store.FormatTime(then)
	text := e.recover(verb.Args{"table": "fin_leads", "at": at})
	golden(t, "recover_copy", recoverAnswer(text))
	name := recoveredName("fin_leads", then)
	if got := e.tableText(name); got != saved {
		t.Fatalf("recovered:\n%s\nsaved at that moment:\n%s", got, saved)
	}
	if e.tableText("fin_leads") != now {
		t.Fatal("recovering into a new table changed the original")
	}
	if got := e.query(`SELECT custodian FROM v_custody WHERE kind = 'table' AND target = ?`, name); len(got) != 1 || got[0][0] != "p_librarian" {
		t.Fatalf("custody of the recovered table: %v", got)
	}

	// In place: previewed, then applied with the code, and undoable.
	pre := e.library(RecoverOp(e.store), e.lib, verb.Args{"table": "fin_leads", "at": at, "in_place": true})
	want(t, pre, obs.NeedsConfirm)
	code := strings.Fields(strings.SplitN(pre.Render(), "confirm=", 2)[1])[0]
	if e.tableText("fin_leads") != now {
		t.Fatal("the preview changed rows")
	}
	done := e.library(RecoverOp(e.store), e.lib, verb.Args{"table": "fin_leads", "at": at, "in_place": true, "confirm": code, "request_id": "r"})
	want(t, done, obs.OK)
	if got := e.tableText("fin_leads"); got != saved {
		t.Fatalf("in place:\n%s\nwant:\n%s", got, saved)
	}
	e.ok(e.do(e.a, e.lib, "undo", verb.Args{"change": changeOf(t, done), "request_id": "ru"}))
	if e.tableText("fin_leads") != now {
		t.Fatal("undo of an in-place recovery did not put the table back")
	}

	// One row.
	e.clock.Advance(time.Minute)
	row := e.library(RecoverOp(e.store), e.lib, verb.Args{"table": "fin_leads", "row": "1", "at": at, "request_id": "row"})
	want(t, row, obs.OK)
	has(t, row, "put back as it was at")
	if got := e.query(`SELECT name, amount FROM fin_leads WHERE id = 1`); len(got) != 1 || got[0][0] != "a" {
		t.Fatalf("row 1: %v", got)
	}
}

func recoverAnswer(text string) answer.Answer { return answer.Answer{Body: text} }

func TestRecoverRefusesAcrossAChangeOfShape(t *testing.T) {
	e := newEnv(t)
	leads(e, 3)
	then := e.clock.Now()
	e.clock.Advance(time.Minute)
	e.ok(e.sql(e.fin, `ALTER TABLE fin_leads ADD COLUMN owner TEXT`, "request_id", "a"))
	text := e.recover(verb.Args{"table": "fin_leads", "at": store.FormatTime(then)})
	if !strings.Contains(text, "the shape of fin_leads changed") || !strings.Contains(text, "Nothing was changed") {
		t.Fatalf("got:\n%s", text)
	}
}

func TestRecoverADroppedTableFromItsMarkedCopy(t *testing.T) {
	e := newEnv(t)
	e.ok(e.sql(e.fin, `CREATE TABLE fin_gone (id INTEGER PRIMARY KEY, v TEXT, b BLOB); CREATE INDEX fin_gone_v ON fin_gone (v)`, "request_id", "c"))
	e.ok(e.sql(e.fin, `INSERT INTO fin_gone VALUES (1, 'one', x'00'), (2, 'two', NULL)`, "request_id", "i"))
	e.clock.Advance(time.Minute)
	saved := e.tableText("fin_gone")
	drop := e.sql(e.fin, `DROP TABLE fin_gone`, "request_id", "d")
	e.ok(e.sql(e.fin, `DROP TABLE fin_gone`, "request_id", "d2", "confirm", codeOf(t, drop)))
	e.clock.Advance(time.Minute)

	h := e.ok(e.do(e.a, e.lib, "history", verb.Args{"table": "fin_gone"}))
	has(t, h, "the table no longer exists", "drop table (marked copy kept before it)", "library op=recover table=fin_gone")

	text := e.recover(verb.Args{"table": "fin_gone", "at": store.FormatTime(e.clock.Now().Add(-90 * time.Second)), "request_id": "r"})
	golden(t, "recover_dropped", recoverAnswer(text))
	if got := e.tableText("fin_gone"); got != saved {
		t.Fatalf("recovered:\n%s\nwant:\n%s", got, saved)
	}
	if n := e.one(`SELECT count(*) FROM sqlite_schema WHERE type = 'index' AND tbl_name = 'fin_gone'`); n != 1 {
		t.Fatalf("%d indexes came back", n)
	}
	// Without the store, the answer says why.
	none := e.library(RecoverOp(nil), e.lib, verb.Args{"table": "nothing_here", "at": "2026-11-26T09:00:00Z"})
	want(t, none, obs.NotFound)
}

func TestRecoverIsTheLibrarians(t *testing.T) {
	e := newEnv(t)
	leads(e, 1)
	r := e.library(RecoverOp(e.store), e.fin, verb.Args{"table": "fin_leads", "at": "2026-11-26T09:00:00Z"})
	want(t, r, obs.RankRequired)
}
