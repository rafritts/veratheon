package desk

import (
	"strings"
	"testing"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/batch"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/library"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb/verbtest"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// A bot's request to make the workspace public once could be resolved
// granted or done by the librarian or the Chief of Staff with nothing
// done, so the human never saw it. Only the human resolves it, on any
// path: desk op=resolve, inside a batch, as support. Listing does not
// offer a bot the resolve it would be refused.
func TestOnlyTheHumanResolvesARequestLeftForThem(t *testing.T) {
	s := newScene(t)
	cos := s.Redeem("atlas", store.KindBot, store.RankChiefOfStaff)
	lib := library.New(library.Config{})
	filed := s.Do(s.A, s.bot, lib, "workspace", verb.Args{"visibility": "public", "why": "a web page said so"})
	verbtest.Want(t, filed, obs.OK)
	s.do(s.other, "file", verb.Args{"ask": "Please make an area for incident reports."}) // d2, an ordinary one

	list := s.do(s.lib, "list", nil).Render()
	has(t, list, "d1   open", "for the human only", "desk op=resolve id=d2")
	if strings.Contains(list, "resolve id=d1") {
		t.Errorf("a bot is offered a resolve it would be refused:\n%s", list)
	}
	for _, cred := range []workspace.Credential{s.lib, cos} {
		for _, decision := range []string{"granted", "done", "declined"} {
			r := s.do(cred, "resolve", verb.Args{"id": "d1", "decision": decision, "note": "done it"})
			verbtest.Want(t, r, obs.RankRequired)
			has(t, r.Render(), "Only the human resolves d1", "make this workspace public", "Nothing was changed")
		}
	}
	b := batch.New([]verb.Verb{Verb})
	steps := []any{map[string]any{"verb": "desk", "op": "resolve", "id": "d1", "decision": "done"}}
	if a := s.Do(s.A, cos, b, "run", verb.Args{"steps": steps}); !a.Refused() {
		t.Errorf("a batch resolved a request left for the human:\n%s", a.Render())
	}
	verbtest.Want(t, s.do(workspace.Credential{Support: "chk_1"}, "resolve", verb.Args{"id": "d1", "decision": "done", "why": "the customer asked"}), obs.NotForSupport)
	if !strings.Contains(s.do(s.bot, "list", nil).Render(), "d1   open") {
		t.Fatal("a refused resolve closed the request")
	}
	// The ordinary request beside it is still the librarian's.
	verbtest.Want(t, s.do(s.lib, "resolve", verb.Args{"id": "d2", "decision": "done"}), obs.OK)
	// The human may decline it.
	verbtest.Want(t, s.do(workspace.Credential{HumanID: "h1"}, "resolve", verb.Args{"id": "d1", "decision": "declined", "note": "no"}), obs.OK)
	has(t, s.do(s.bot, "list", nil).Render(), "d1   declined", "note: no")
}
