package source

import (
	"context"
	"database/sql"
	"strings"
	"testing"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/note"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/store"
)

// A source that names a doc, by its path or as a reference, is the doc,
// not text; a doc can be the item of a declare and a trace.
func TestDocsInLineage(t *testing.T) {
	s := newScene(t)
	s.Setup(func(ctx context.Context, conn *sql.Conn, now time.Time) error {
		_, err := store.CreateDoc(ctx, conn, store.Doc{Path: "general/q3.pdf", Type: "application/pdf", Size: 10,
			SHA256: strings.Repeat("d", 64), Author: "p_sales-bot"}, now)
		return err
	})
	w := s.ok(s.sales, note.Verb, "write", verb.Args{"path": "general/summary", "body": "short", "sources": []any{"general/q3.pdf"}})
	has(t, w.Render(), "sources: 1 declared")
	tr := s.ok(s.sales, Verb, "trace", verb.Args{"item": "general/q3.pdf"})
	has(t, tr.Render(), "trace: general/q3.pdf (doc)", "used by (1 link):", "general/summary (note)")
	d := s.ok(s.sales, Verb, "declare", verb.Args{"item": "#general/q3.pdf", "sources": []any{"#general/summary"}})
	has(t, d.Render(), "did:        source declare  general/q3.pdf", "general/summary (note)")
	up := s.ok(s.sales, Verb, "trace", verb.Args{"item": "general/summary"})
	has(t, up.Render(), "general/q3.pdf (doc)")
	hasNot(t, up.Render(), "(text)")
}
