package note

import (
	"strings"
	"testing"

	"github.com/rafritts/veratheon/internal/mcp/verb"
)

// A Convention's writer is told it is one, and how a briefing shows it.
func TestAConventionsReceiptSaysHowBriefingsShowIt(t *testing.T) {
	e := newRulesEnv(t)
	short := e.ok(e.tyrant, "write", verb.Args{"path": "library/style", "body": "Keep notes concise."}).Render()
	has(t, short, "Convention: this note is one, shown whole in the briefing")
	long := e.ok(e.human, "write", verb.Args{"path": "library/long", "body": strings.Repeat("Check the source twice. ", 30)}).Render()
	has(t, long, "Convention: this note is one; at 719 B, over 600 B, briefings show its title and note op=read path=library/long")
	other := e.ok(e.tyrant, "write", verb.Args{"path": "general/x", "body": "Not one."}).Render()
	if strings.Contains(other, "Convention:") {
		t.Errorf("a note outside library/ is called a Convention:\n%s", other)
	}
}
