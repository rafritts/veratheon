package issue

import (
	"strings"
	"testing"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/library"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb/verbtest"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

// The worked examples of enter op=guide topic=issues, as the librarian
// sends them: only one group opens issues and the rest read and comment; a
// triage group closes anything; a guest is let in to one problem.
func TestReconfiguringIssuesWithGrants(t *testing.T) {
	s := newScene(t)
	lib := library.New(library.Config{})
	librarian := func(op string, args verb.Args) {
		t.Helper()
		verbtest.Want(t, s.Do(s.A, s.lib, lib, op, args), obs.OK)
	}
	verbtest.Want(t, s.do(s.sales, "open", verb.Args{"title": "Renewal emails bounce"}), obs.OK)

	// Only finance opens; everyone else reads and comments.
	librarian("revoke", verb.Args{"who": "@everyone", "level": "write", "on": "area issues"})
	librarian("grant", verb.Args{"who": "@everyone", "level": "read", "on": "area issues"})
	librarian("grant", verb.Args{"who": "@finance", "level": "write", "on": "area issues"})
	refused := s.do(s.sales, "open", verb.Args{"title": "Invoice PDFs are blank"})
	verbtest.Want(t, refused, obs.NoWriteGrant)
	has(t, refused.Render(), "write on issues/")
	verbtest.Want(t, s.do(s.sales, "comment", verb.Args{"id": "1", "body": "Still bouncing."}), obs.OK)
	verbtest.Want(t, s.do(s.fin, "open", verb.Args{"title": "Invoice PDFs are blank"}), obs.OK)
	// Its opener keeps its standing to close, whatever the Grants say.
	verbtest.Want(t, s.do(s.sales, "close", verb.Args{"id": "1", "note": "Fixed the sender."}), obs.OK)

	// A triage group closes anything, through manage.
	verbtest.Want(t, s.do(s.ops, "close", verb.Args{"id": "2", "note": "dup"}), obs.NoManageGrant)
	librarian("group", verb.Args{"name": "triage", "purpose": "Sorts issues."})
	librarian("join", verb.Args{"who": "@ops-bot", "group": "triage"})
	librarian("grant", verb.Args{"who": "@triage", "level": "manage", "on": "area issues"})
	closed := s.do(s.ops, "close", verb.Args{"id": "2", "note": "Done upstream.", "as": "dropped"})
	verbtest.Want(t, closed, obs.OK)
	has(t, closed.Render(), "manage on issues/, through")
	if v := s.via("close"); !strings.Contains(v, "grant:") {
		t.Errorf("via = %q, want the triage Grant", v)
	}

	// A guest holds nothing until granted, then reads and comments.
	verbtest.Want(t, s.do(s.guest, "read", verb.Args{"id": "1"}), obs.NoReadGrant)
	librarian("grant", verb.Args{"who": "@visitor-x", "level": "read", "on": "area issues"})
	verbtest.Want(t, s.do(s.guest, "comment", verb.Args{"id": "1", "body": "Seen it on our side too."}), obs.OK)
	verbtest.Want(t, s.do(s.guest, "open", verb.Args{"title": "Guest problem"}), obs.NoWriteGrant)
}
