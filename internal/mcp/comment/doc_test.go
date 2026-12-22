package comment

import (
	"context"
	"database/sql"
	"strings"
	"testing"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb/verbtest"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
)

// A thread can sit on a doc, a version of it or lines of its text, and a
// reference to a doc in a comment arrives with what it is and the call
// that reads it.
func TestCommentsOnDocs(t *testing.T) {
	s := newScene(t)
	s.Setup(func(ctx context.Context, conn *sql.Conn, now time.Time) error {
		_, err := store.CreateDoc(ctx, conn, store.Doc{Path: "general/q3.pdf", Type: "application/pdf", Size: 10,
			SHA256: strings.Repeat("c", 64), Text: "Q3\nrevenue up\ncosts down\n", HasText: true, Author: "p_fin-bot"}, now)
		return err
	})
	verbtest.Want(t, s.do(s.bot, "add", verb.Args{"on": "general/q3.pdf L2", "body": "Is this right? See #general/q3.pdf v1 and #general/q3 v1..v1."}), obs.OK)
	got := s.do(s.bot, "read", verb.Args{"id": "c1"}).Render()
	has(t, got, "#general/q3.pdf L2", "line 2 of doc general/q3.pdf", "| revenue up", "call: doc op=read path=general/q3.pdf lines=2",
		"version 1 of doc general/q3.pdf (current is 1)", "call: doc op=read path=general/q3.pdf version=1")
	verbtest.Want(t, s.do(s.bot, "add", verb.Args{"on": "general/q3.pdf", "body": "Whole doc."}), obs.OK)
	list := s.do(s.bot, "list", verb.Args{"on": "general/q3.pdf"}).Render()
	has(t, list, "c1", "c2")
	far := s.do(s.bot, "add", verb.Args{"on": "general/q3.pdf L9", "body": "x"})
	verbtest.Want(t, far, obs.BadRequest)
	has(t, far.Render(), "Doc general/q3.pdf has 3 lines, so it has no line 9 to comment on.")
}
