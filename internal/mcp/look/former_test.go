package look

import (
	"context"
	"database/sql"
	"strconv"
	"testing"
	"time"

	"github.com/rafritts/veratheon/internal/mcp/note"
	"github.com/rafritts/veratheon/internal/mcp/verb"
	"github.com/rafritts/veratheon/internal/mcp/verb/verbtest"
	"github.com/rafritts/veratheon/internal/obs"
	"github.com/rafritts/veratheon/internal/store"
)

// look answers names that are not paths here: a pointer, an old file name
// a note was made from, where a note was before it moved; a row names the
// notes that refer to it; and a name that is nothing offers find.
func TestLookAtNamesFromElsewhere(t *testing.T) {
	s := newScene(t)
	s.Setup(func(ctx context.Context, conn *sql.Conn, now time.Time) error {
		if _, err := store.InsertPointer(ctx, conn, store.Pointer{Name: "pr-7", System: "github", Address: "https://example.com/pr/7",
			Area: "general", Description: "Moves the plan to Friday.", MadeBy: store.TyrantID, MadeAt: now}); err != nil {
			return err
		}
		plan, err := store.NoteByPath(ctx, conn, "general/plan")
		if err != nil {
			return err
		}
		if _, err := store.InsertLink(ctx, conn, store.Link{FromKind: "note", FromKey: strconv.FormatInt(plan.ID, 10), ToKind: "text",
			ToKey: "ops/plan_FINAL_v2.md", DeclaredBy: store.HumanID, DeclaredAt: now}); err != nil {
			return err
		}
		if _, err := conn.ExecContext(ctx, `CREATE TABLE general_leads (id INTEGER PRIMARY KEY, name TEXT); INSERT INTO general_leads (name) VALUES ('Ann')`); err != nil {
			return err
		}
		return store.RegisterTable(ctx, conn, store.TableRecord{Name: "general_leads", Area: "general", CreatedBy: store.TyrantID, CreatedAt: now})
	})
	s.write(s.tyrant, "general/ann", "Ann", "Ann is #general_leads/1.\n")
	verbtest.Want(t, s.change(s.tyrant, note.Verb, "move", verb.Args{"path": "general/draft", "to": "general/draft-old", "based_on": 1}), obs.OK)

	a := s.look(s.tyrant, "show", verb.Args{"at": "pr-7"})
	verbtest.Want(t, a, obs.OK)
	has(t, a.Render(), "look: pr-7  (pointer, area general", "lives in: github, at https://example.com/pr/7", "source op=trace item=pr-7")

	a = s.look(s.tyrant, "show", verb.Args{"at": "ops/plan_FINAL_v2.md"})
	has(t, a.Render(), "nothing is at ops/plan_FINAL_v2.md now", "general/plan · note made from it", "look at=general/plan")
	a = s.look(s.tyrant, "show", verb.Args{"at": "general/draft"})
	has(t, a.Render(), "general/draft-old · note moved from there")

	a = s.look(s.tyrant, "show", verb.Args{"at": "#general_leads/1"})
	has(t, a.Render(), "what refers to it: 1 note (general/ann)")

	a = s.look(s.tyrant, "show", verb.Args{"at": "general/zebra-notes.md"})
	verbtest.Want(t, a, obs.NotFound)
	has(t, a.Render(), "find q=zebra-notes")
}
