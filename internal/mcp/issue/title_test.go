package issue

import (
	"testing"
	"unicode/utf8"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb/verbtest"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

// issue op=list once cut "Malformed phone: Lantern Security
// Patrols (#22 in…", losing the record that told the issues apart.
func TestCutTitleKeepsTheReferencesItLoses(t *testing.T) {
	long := "Malformed phone: Lantern Security Patrols and Night Watch Services (#22 in sales_metro_businesses)"
	short := "Malformed phone: Lantern Security Patrols (#22 in sales_metro_businesses)"
	// What the list showed before.
	if got := answer.Clip(short, 70); got != "Malformed phone: Lantern Security Patrols (#22 in…" {
		t.Fatalf("Clip = %q", got)
	}
	for _, c := range []struct {
		title string
		n     int
		want  string
	}{
		{"Q3 totals wrong", 70, `"Q3 totals wrong"`},
		{long, 70, `"Malformed phone: Lantern Security Patrols…" (also #22 in sales_metro_businesses)`},
		{short, 70, `"Malformed phone: Lantern Security Patrols (#22 in sales_metro_businesses)"`},
		{short, 60, `"Malformed phone: Lantern…" (also #22 in sales_metro_businesses)`},
		{"See #finance/q3-summary and the long tail of words that goes on and on and on", 40,
			`"See #finance/q3-summary and the long…"`},
		{"A long title with no references in it at all, that goes well past the cut", 40,
			`"A long title with no references in it…"`},
	} {
		got := quoteTitle(c.title, c.n)
		if got != c.want {
			t.Errorf("quoteTitle(%q, %d) =\n %s\nwant\n %s", c.title, c.n, got, c.want)
		}
		if utf8.RuneCountInString(got) > c.n+titleSlack+2 {
			t.Errorf("quoteTitle(%q, %d) is %d runes, longer than the cut allows", c.title, c.n, utf8.RuneCountInString(got))
		}
	}
}

// A bare #2 in a title links nothing, and the open says so with the forms
// that would link.
func TestBareNumberInTitleIsNamed(t *testing.T) {
	s := newScene(t)
	a := s.do(s.sales, "open", verb.Args{"title": "Brightline (#2) repeats Brightline Ltd (#18)"})
	verbtest.Want(t, a, obs.OK)
	has(t, a.Render(), `title: #2, #18 link nothing; a row is #<table>/2 or "#2 in <table>", an issue #issues/2`)
	again := s.do(s.ops, "open", verb.Args{"title": "Brightline (#2) repeats Brightline Ltd (#18)"})
	verbtest.Want(t, again, obs.LikelyDuplicate)
	has(t, again.Render(), "In the title, #2, #18 link nothing")
	hasNot(t, s.do(s.sales, "open", verb.Args{"title": "Lantern Security phone wrong (#issues/1)"}).Render(), "link nothing", "links nothing")
}
