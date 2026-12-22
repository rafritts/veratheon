package issue

import (
	"testing"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb/verbtest"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

// as=duplicate closes an issue as dropped, its note naming the issue it
// repeats; an unknown issue, itself, or of= without as=duplicate is
// refused.
func TestCloseAsDuplicateOfAnother(t *testing.T) {
	s := newScene(t)
	verbtest.Want(t, s.do(s.sales, "open", verb.Args{"title": "Q3 revenue totals disagree with the ledger"}), obs.OK)
	verbtest.Want(t, s.do(s.ops, "open", verb.Args{"title": "Website checkout returns an error"}), obs.OK)

	for _, c := range []verb.Args{
		{"id": "2", "note": "same", "as": "duplicate"},
		{"id": "2", "note": "same", "as": "duplicate", "of": "2"},
		{"id": "2", "note": "same", "as": "dropped", "of": "1"},
		{"id": "2", "note": "same", "as": "duplicate", "of": "first"},
	} {
		if _, err := closeOp.Build(c); err == nil {
			t.Errorf("%v was accepted", c)
		}
	}
	unknown := s.do(s.ops, "close", verb.Args{"id": "2", "note": "same", "as": "duplicate", "of": "#issues/9"})
	verbtest.Want(t, unknown, obs.NotFound)
	has(t, unknown.Render(), "There is no issue #issues/9")

	closed := s.do(s.ops, "close", verb.Args{"id": "2", "note": "Same ledger gap.", "as": "duplicate", "of": "#issues/1"})
	verbtest.Want(t, closed, obs.OK)
	has(t, closed.Render(), "(dropped, duplicate of #issues/1)", `"duplicate of #issues/1: Same ledger gap."`, "#issues/1")
	read := s.do(s.ops, "read", verb.Args{"id": "2"}).Render()
	has(t, read, "duplicate of #issues/1")

	if got := duplicateNote(1, "duplicate of #issues/1, as said"); got != "duplicate of #issues/1, as said" {
		t.Errorf("a note naming the issue was changed: %q", got)
	}
	if got := duplicateNote(1, ""); got != "duplicate of #issues/1" {
		t.Errorf("empty note: %q", got)
	}
}
