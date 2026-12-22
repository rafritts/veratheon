package look

import (
	"context"
	"database/sql"
	"strings"
	"testing"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/note"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb/verbtest"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
)

// withDocAndTable adds a doc under finance/ and a table finance-bot keeps,
// which the readers group may read.
func withDocAndTable(s *scene) {
	s.Setup(func(ctx context.Context, conn *sql.Conn, now time.Time) error {
		if _, err := store.CreateDoc(ctx, conn, store.Doc{Path: "finance/q3.pdf", Type: "application/pdf", Size: 2048,
			SHA256: strings.Repeat("b", 64), Text: "Q3 report\nrevenue up\ncosts down\n", HasText: true,
			Description: "The Q3 report.", Author: "p_finance-bot"}, now); err != nil {
			return err
		}
		if _, err := conn.ExecContext(ctx, `CREATE TABLE fin_leads (id INTEGER PRIMARY KEY, company TEXT);
			INSERT INTO fin_leads VALUES (42, 'Northwind')`); err != nil {
			return err
		}
		if err := store.RegisterTable(ctx, conn, store.TableRecord{Name: "fin_leads", Area: "finance", Description: "Leads.",
			CreatedBy: "p_finance-bot", CreatedAt: now}); err != nil {
			return err
		}
		return store.InsertGrant(ctx, conn, store.Grant{Group: "readers", Level: "read", OnKind: "table", Target: "fin_leads", MadeAt: now})
	})
}

// Docs, changes between versions, tables and rows resolve to the calls
// that fetch them, each a call that works.
func TestResolveDocsChangesTablesAndRows(t *testing.T) {
	s := newScene(t)
	withDocAndTable(s)
	verbtest.Want(t, s.Do(s.A, s.finance, note.Verb, "edit", verb.Args{"path": "finance/q3", "edits": []any{map[string]any{"old": "up", "new": "way up"}}}), obs.OK)
	text := s.look(s.sales, "resolve", verb.Args{"ref": "#finance/q3.pdf #finance/q3.pdf L2-3 #finance/q3 v1..v2 #fin_leads #fin_leads/42 #finance/q3.pdf v1..v2"}).Render()
	has(t, text,
		"is:    doc finance/q3.pdf (version 1, application/pdf, 2.0 KB)\n  call:  doc op=read path=finance/q3.pdf\n  you:   read, through group readers",
		"call:  doc op=read path=finance/q3.pdf lines=2-3",
		"is:    the change from version 1 to 2 of note finance/q3 (current is 2)\n  call:  note op=diff path=finance/q3 from=1 to=2",
		"is:    table fin_leads\n  call:  record op=describe table=fin_leads\n         record op=sql sql=\"SELECT * FROM fin_leads LIMIT 20\"",
		"is:    one row of table fin_leads, identified by id",
		"call:  record op=sql sql=\"SELECT * FROM fin_leads WHERE id = 42\"",
		"docs are not diffed: read each version")
	hasNot(t, text, "revenue up", "Northwind")

	guest := s.look(s.guest, "resolve", verb.Args{"ref": "#fin_leads/42"}).Render()
	has(t, guest, "call:  none you can make: no Grant gives you read on it", "desk op=file")
	hasNot(t, guest, "record op=sql")
}

// look shows a doc as it shows a note, a table's facts and first rows, a row, and a
// change; each next call exists.
func TestLookAtDocsTablesRowsAndChanges(t *testing.T) {
	s := newScene(t)
	withDocAndTable(s)
	s.write(s.finance, "finance/memo", "Memo", "See #finance/q3.pdf L2 and #fin_leads/42.\n")

	doc := s.look(s.sales, "show", verb.Args{"at": "#finance/q3.pdf L2-3"}).Render()
	has(t, doc, "look: finance/q3.pdf  (doc)", "description: \"The Q3 report.\"", "lines 2–3:\n    | revenue up\n    | costs down",
		"what refers to it: 1 note (finance/memo)", "sources: none declared", "doc op=read path=finance/q3.pdf lines=2-3")

	table := s.look(s.sales, "show", verb.Args{"at": "#fin_leads"}).Render()
	has(t, table, "look: #fin_leads  (table)\n  1 row · 2 columns: id integer (key), company text", "description: \"Leads.\"",
		"made by finance-bot", "what refers to it: 1 note (finance/memo)", "where:", "custodian finance-bot",
		"record op=describe table=fin_leads", "record op=status table=fin_leads")
	// Three bots looked at a table and spent a call finding it had rows:
	// the view shows the first ones.
	has(t, table, "rows: all 1\n    id 42 · company Northwind")

	row := s.look(s.sales, "show", verb.Args{"at": "#fin_leads/42"}).Render()
	has(t, row, "id 42 · company Northwind", `record op=sql sql="SELECT * FROM fin_leads WHERE id = 42"`)
	verbtest.Want(t, s.look(s.guest, "show", verb.Args{"at": "#fin_leads"}), obs.NoReadGrant)

	named := s.change(s.sales, Verb, "name", verb.Args{"handle": "q3pack", "at": "#finance/q3.pdf L2"})
	verbtest.Want(t, named, obs.OK)
	has(t, named.Render(), "#q3pack now names lines 2–2 of the text of doc finance/q3.pdf")
	has(t, s.look(s.sales, "resolve", verb.Args{"ref": "#q3pack"}).Render(), "names: #finance/q3.pdf L2", "call:  doc op=read path=finance/q3.pdf lines=2-2")
	has(t, s.look(s.sales, "show", verb.Args{"at": "finance/q3.pdf"}).Render(), "handles: #q3pack (lines 2–2, by you)")
	verbtest.Want(t, s.change(s.sales, Verb, "name", verb.Args{"handle": "chg", "at": "#finance/q3 v1..v2"}), obs.BadRequest)
}

// Resolving a row says whether it is there now under the Grant
// the read would use, keeps the query either way, and words a row the
// caller may not read exactly like an absent one. A note or comment that
// refers to such a row is warned, not refused. A row that did not exist
// once resolved with the same confidence as a real one.
func TestResolveARowSaysWhetherItIsThere(t *testing.T) {
	s := newScene(t)
	withDocAndTable(s)
	there := s.look(s.sales, "resolve", verb.Args{"ref": "#fin_leads/42"})
	verbtest.Want(t, there, obs.OK)
	has(t, there.Render(), "is:    one row of table fin_leads, identified by id: there now (the read is the fresh fetch, so this can go stale)",
		`call:  record op=sql sql="SELECT * FROM fin_leads WHERE id = 42"`)
	absent := s.look(s.sales, "resolve", verb.Args{"ref": "#fin_leads/999"})
	verbtest.Want(t, absent, obs.OK)
	has(t, absent.Render(), "is:    one row of table fin_leads, identified by id: no row of fin_leads with id 999 that you can read now (the read is the fresh fetch, so this can change)",
		`call:  record op=sql sql="SELECT * FROM fin_leads WHERE id = 999"`)

	isLine := func(text string) string {
		for _, l := range strings.Split(text, "\n") {
			if strings.HasPrefix(l, "  is:") {
				return l
			}
		}
		return ""
	}
	g42 := isLine(s.look(s.guest, "resolve", verb.Args{"ref": "#fin_leads/42"}).Render())
	g999 := isLine(s.look(s.guest, "resolve", verb.Args{"ref": "#fin_leads/999"}).Render())
	if g42 == "" || strings.Replace(g42, "42", "999", 1) != g999 {
		t.Fatalf("a row the caller may not read reads differently from an absent one:\n%s\n%s", g42, g999)
	}

	w := s.Do(s.A, s.finance, note.Verb, "write", verb.Args{"path": "finance/leads-memo", "body": "See #fin_leads/42 and #fin_leads/999.\n"})
	verbtest.Want(t, w, obs.OK)
	has(t, w.Render(), "references: #fin_leads/42 found, 1 row not there that you can read now (#fin_leads/999; kept as written, and checked again when read)")
}

// A table's foreign keys are shown when look shows the table.
func TestLookAtATableShowsItsForeignKeys(t *testing.T) {
	s := newScene(t)
	withDocAndTable(s)
	s.Setup(func(ctx context.Context, conn *sql.Conn, now time.Time) error {
		_, err := conn.ExecContext(ctx, `CREATE TABLE fin_calls (id INTEGER PRIMARY KEY, lead INTEGER REFERENCES fin_leads(id))`)
		if err != nil {
			return err
		}
		if err := store.RegisterTable(ctx, conn, store.TableRecord{Name: "fin_calls", Area: "finance", CreatedBy: "p_finance-bot", CreatedAt: now}); err != nil {
			return err
		}
		return store.InsertGrant(ctx, conn, store.Grant{Group: "readers", Level: "read", OnKind: "table", Target: "fin_calls", MadeAt: now})
	})
	has(t, s.look(s.sales, "show", verb.Args{"at": "#fin_calls"}).Render(), "foreign keys: lead references fin_leads(id)")
}
