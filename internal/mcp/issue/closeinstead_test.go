package issue

import (
	"strings"
	"testing"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
)

// status=done on op=change is well formed but belongs to op=close: the
// refusal's fix: line is that close, not op=change's stock example.
func TestChangeToDoneIsRedirectedToClose(t *testing.T) {
	_, err := changeOp.Build(verb.Args{"id": "14", "status": "done", "note": "Totals match"})
	if err == nil || !strings.Contains(err.Error(), "closes the issue: use issue op=close") {
		t.Fatalf("got %v", err)
	}
	c, ok := answer.Redirected(err)
	if want := `issue op=close id=14 note="Totals match" as=done`; !ok || c.String() != want {
		t.Errorf("fix %v, want %s", c, want)
	}
	_, err = changeOp.Build(verb.Args{"id": "14", "status": "finished"})
	if _, ok := answer.Redirected(err); err == nil || ok {
		t.Errorf("a malformed status is redirected: %v", err)
	}
}
