package server

import (
	"fmt"
	"strings"
	"testing"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
)

// bigVerb has enough ops that its full help is over the budget.
func bigVerb() verb.Verb {
	v := verb.Verb{Name: "big", Summary: "Many ops."}
	for i := range 30 {
		v.Ops = append(v.Ops, verb.Op{Name: fmt.Sprintf("op%02d", i), Rank: "librarian",
			Summary: "Does a thing (with care; really). Then explains at some length how it does it.",
			Args: []verb.Arg{
				{Name: "path", Type: verb.String, Required: true, Summary: "Where it is, with a long explanation of the shape."},
				{Name: "depth", Type: verb.Integer, Summary: "How deep, also explained at length here."},
			}})
	}
	return v
}

func smallVerb() verb.Verb {
	return verb.Verb{Name: "note", Summary: "Read and write notes.", Ops: []verb.Op{
		{Name: "read", Summary: "Read a note.", Args: []verb.Arg{{Name: "path", Type: verb.String, Required: true, Summary: "Note path."}}},
		{Name: "write", Summary: "Write a note.", Mutates: true, Args: []verb.Arg{{Name: "path", Type: verb.String, Required: true, Summary: "Note path."}, {Name: "body", Type: verb.String, Required: true, Summary: "Note body."}}},
	}}
}

func TestHelp(t *testing.T) {
	small, big := smallVerb(), bigVerb()
	full, _ := help(small, map[string]any{})
	for _, o := range small.Ops {
		if !strings.Contains(full.Body, "op="+o.Name+"  ") || !strings.Contains(full.Body, "e.g. "+example(small, o).String()) {
			t.Errorf("full help lacks op %s or its example:\n%s", o.Name, full.Body)
		}
	}
	idx, _ := help(big, map[string]any{})
	if len(idx.Body) > helpBudget {
		t.Fatalf("index is %d bytes, over %d", len(idx.Body), helpBudget)
	}
	for _, want := range []string{"op=op07 path [depth]  Does a thing (with care; really). *", "* rank librarian or above.", "big op=help about=<op>"} {
		if !strings.Contains(idx.Body, want) {
			t.Errorf("index lacks %q:\n%s", want, idx.Body)
		}
	}
	one, _ := help(big, map[string]any{"about": "op07"})
	for _, want := range []string{"op=op07  Does a thing", "path         string, required. Where it is", "depth        integer.", "e.g. big op=op07 path=general/plan", "Every op also takes"} {
		if !strings.Contains(one.Body, want) {
			t.Errorf("about=op07 lacks %q:\n%s", want, one.Body)
		}
	}
	bad, _ := help(big, map[string]any{"about": "op7"})
	if !bad.Refused() || len(bad.Refusal.Closest) == 0 || bad.Refusal.Fix == nil || bad.Refusal.Fix.Op != helpOp {
		t.Fatalf("about=op7:\n%s", bad.Render())
	}
}

func TestFirstClause(t *testing.T) {
	cases := map[string]string{
		"Create an area (name and purpose; folder and prefix). Then more.": "Create an area (name and purpose; folder and prefix).",
		"The map: areas and folders.":                                      "The map.",
		"Would this bot be allowed; if not, what":                          "Would this bot be allowed.",
		"No stop at all": "No stop at all.",
	}
	for in, want := range cases {
		if got := firstClause(in); got != want {
			t.Errorf("firstClause(%q) = %q, want %q", in, got, want)
		}
	}
}

// An op whose argument is a list shows it in its example as the array a
// bot sends, not as an escaped string, which a bot took for a string to
// send.
func TestHelpShowsListExamplesAsSent(t *testing.T) {
	v := verb.Verb{Name: "note", Ops: []verb.Op{{Name: "edit", Summary: "Edit.", Args: []verb.Arg{
		{Name: "edits", Type: verb.List, Required: true, Summary: "Replacements.", Example: `[{"old": "Ship on Friday.", "new": "Ship on Monday."}]`},
	}}}}
	a, _ := help(v, map[string]any{"about": "edit"})
	text := a.Render()
	if !strings.Contains(text, `e.g. note op=edit edits=[{"old": "Ship on Friday.", "new": "Ship on Monday."}]`) || strings.Contains(text, `\"`) {
		t.Fatalf("the list example is not shown as sent:\n%s", text)
	}
}

// issue op=help read "op=change id [title body based_on …]", and a bot
// sent body alone and was refused: an argument that needs another is
// shown paired with it.
func TestHelpIndexPairsAnArgumentWithTheOneItNeeds(t *testing.T) {
	v := bigVerb()
	v.Ops[0].Args = append(v.Ops[0].Args,
		verb.Arg{Name: "body", Type: verb.String, Summary: "Text; needs based_on.", Needs: "based_on"},
		verb.Arg{Name: "based_on", Type: verb.Integer, Summary: "The version you read."})
	idx, _ := help(v, map[string]any{})
	if !strings.Contains(idx.Body, "op=op00 path [depth body+based_on]  ") {
		t.Errorf("the index does not pair body with based_on:\n%s", idx.Body)
	}
}
