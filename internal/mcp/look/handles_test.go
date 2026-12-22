package look

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/note"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb/verbtest"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

func (s *scene) change(cred workspace.Credential, v verb.Verb, op string, args verb.Args) answer.Answer {
	s.T.Helper()
	return s.Do(s.A, cred, v, op, args)
}

// A handle names what a bot found, is used as #name anywhere a reference
// goes, follows its note when it moves, never shadows a real name, and is
// removed only by its maker or the librarian.
func TestHandles(t *testing.T) {
	s := newScene(t)
	s.Setup(func(ctx context.Context, conn *sql.Conn, now time.Time) error {
		_, err := conn.ExecContext(ctx, `CREATE TABLE leads (id INTEGER PRIMARY KEY)`)
		return err
	})
	named := s.change(s.sales, Verb, "name", verb.Args{"handle": "q3", "at": "#finance/q3 L2-3"})
	verbtest.Want(t, named, obs.OK)
	golden(t, "name", named.Render())
	has(t, named.Render(), "did:        look name  #q3", "changed:    #q3 now names lines 2–3 of note finance/q3",
		"undo:       look op=unname handle=q3", "look op=resolve ref=#q3")

	verbtest.Want(t, s.change(s.finance, Verb, "name", verb.Args{"handle": "Q3", "at": "#general/plan"}), obs.Conflict)
	shadow := s.change(s.sales, Verb, "name", verb.Args{"handle": "leads", "at": "#general/plan"})
	verbtest.Want(t, shadow, obs.Conflict)
	has(t, shadow.Render(), "A table is called leads, and a handle of that name would hide it.")
	verbtest.Want(t, s.change(s.sales, Verb, "name", verb.Args{"handle": "secret", "at": "#home/finance-bot/secret"}), obs.NoReadGrant)
	verbtest.Want(t, s.change(s.sales, Verb, "name", verb.Args{"handle": "again", "at": "#q3"}), obs.BadRequest)
	verbtest.Want(t, s.change(s.sales, Verb, "name", verb.Args{"handle": "x/y", "at": "#general/plan"}), obs.BadRequest)

	res := s.look(s.sales, "resolve", verb.Args{"ref": "#q3"}).Render()
	has(t, res, "resolve: #q3\n  handle: made by you just now\n  names: #finance/q3 L2-3\n  is:    lines 2–3 of note finance/q3",
		"call:  note op=read path=finance/q3 lines=2-3")
	hasNot(t, res, "Revenue")
	has(t, s.look(s.finance, "show", verb.Args{"at": "#q3"}).Render(), "lines 2–3:\n    | ## Revenue\n    | up")

	s.write(s.finance, "general/memo", "Memo", "The figures are in #q3.\n")
	look := s.look(s.finance, "show", verb.Args{"at": "finance/q3"}).Render()
	has(t, look, "what refers to it: 1 note (general/memo)", "handles: #q3 (lines 2–3, by sales-bot)")

	moved := s.change(s.finance, note.Verb, "move", verb.Args{"path": "finance/q3", "to": "finance/2026/q3", "based_on": 1})
	verbtest.Want(t, moved, obs.OK)
	has(t, s.look(s.sales, "resolve", verb.Args{"ref": "#q3"}).Render(), "names: #finance/2026/q3 L2-3")

	verbtest.Want(t, s.change(s.finance, Verb, "unname", verb.Args{"handle": "q3"}), obs.NoManageGrant)
	gone := s.change(s.sales, Verb, "unname", verb.Args{"handle": "q3"})
	verbtest.Want(t, gone, obs.OK)
	has(t, gone.Render(), "references: 1 note uses #q3; it now names nothing there",
		`undo:       look op=name handle=q3 at="#finance/2026/q3 L2-3"`)
	verbtest.Want(t, s.change(s.sales, Verb, "unname", verb.Args{"handle": "q3"}), obs.NotFound)
	if n := verbtest.Read(s.World, func(ctx context.Context, conn *sql.Conn) ([]string, error) {
		return store.HandleNames(ctx, conn)
	}); len(n) != 0 {
		t.Fatal(n)
	}
}
