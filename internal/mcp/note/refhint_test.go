package note

import (
	"testing"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
)

// A bot wrote #issues meaning the issue list and was told only that it
// links nothing; it is told the forms that do link.
func TestABareWorkAreaReferenceSaysWhatLinks(t *testing.T) {
	e := newEnv(t)
	a := e.ok(e.sales, "write", verb.Args{"path": "general/plan", "body": "File it in #issues, then add it to #queues."})
	has(t, a.Render(),
		"2 not found (#issues; an issue is linked as #issues/<n>; the issue list is not · #queues; a queue is linked as #queues/<name> and an item as #queues/<name>/<n>; the queue list is not)")
	hasNot(t, a.Render(), "look op=resolve")
}
