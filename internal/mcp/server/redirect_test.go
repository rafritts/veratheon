package server

import (
	"strings"
	"testing"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/itempath"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/note"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
)

// look at=queues/vetting was once refused with a sentence naming
// queue op=read queue=vetting, then "fix: look op=show at=general/plan",
// look's stock example. A refusal whose code knows the call has it as fix.
func TestARedirectedRefusalFixesWithTheCallItNames(t *testing.T) {
	v := verb.Verb{Name: "look"}
	op := verb.Op{Name: "show", Args: []verb.Arg{{Name: "at", Type: verb.String, Example: "general/plan"}}}
	for _, c := range []struct{ at, fix string }{
		{"queues/vetting", "queue op=read queue=vetting"},
		{"issues/14", "issue op=read id=14"},
	} {
		_, err := itempath.Clean("at", c.at)
		a, _ := badArgument(v, op, map[string]any{"at": c.at}, err)
		text := a.Render()
		if !strings.Contains(text, "fix:     "+c.fix) || strings.Contains(text, "general/plan") {
			t.Errorf("at=%s:\n%s", c.at, text)
		}
		// Refused once the workspace is open, the same fix.
		if r := answer.Refuse(err); r.Fix == nil || r.Fix.String() != c.fix {
			t.Errorf("at=%s: Refuse fix = %v", c.at, r.Fix)
		}
	}
	// A malformed argument still gets the op's own call, mended.
	_, err := itempath.Clean("at", "")
	a, _ := badArgument(v, op, map[string]any{"at": ""}, err)
	if text := a.Render(); !strings.Contains(text, "fix:     look op=show at=") {
		t.Errorf("empty at:\n%s", text)
	}
}

// A closer wanted the title "Outreach: Kestrel Couriers" in the path and
// was shown path=general/plan (trial 19). The fix carries the path it sent,
// slugged, and the refusal says the title is set with title=.
func TestANotePathWithASpaceIsMendedInTheFix(t *testing.T) {
	var write verb.Op
	for _, o := range note.Verb.Ops {
		if o.Name == "write" {
			write = o
		}
	}
	raw := map[string]any{"path": "general/Outreach: Kestrel Couriers", "body": "x"}
	_, err := write.Build(verb.Args(raw))
	a, _ := badArgument(note.Verb, write, raw, err)
	text := a.Render()
	for _, want := range []string{"fix:     note op=write path=general/outreach-kestrel-couriers", "is set with title="} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in:\n%s", want, text)
		}
	}
	if strings.Contains(text, "general/plan") {
		t.Errorf("stock example in:\n%s", text)
	}
}
