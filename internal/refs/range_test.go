package refs

import (
	"strings"
	"testing"
)

// "#issues/1 to #issues/5" was read as two references, not five.
func TestARangeOfIssuesNamesEachIssue(t *testing.T) {
	for _, c := range []struct{ text, want string }{
		{"see #issues/1 to #issues/5.", "issues/1 issues/2 issues/3 issues/4 issues/5"},
		{"#issues/3 through #issues/4", "issues/3 issues/4"},
		{"#issues/3 – #issues/5", "issues/3 issues/4 issues/5"},
		{"#issues/3 - #issues/5", "issues/3 issues/4 issues/5"},
		{"#issues/3 and #issues/5", "issues/3 issues/5"},
		{"#issues/5 to #issues/3", "issues/5 issues/3"},
		{"#issues/1 to #notes/x", "issues/1 notes/x"},
		{"#issues/1 to\n#issues/4", "issues/1 issues/4"},
		// Past the cap a range is its two ends.
		{"#issues/1 to #issues/21", "issues/1 issues/21"},
		{"#issues/1 to #issues/20", "issues/1 issues/2 issues/3 issues/4 issues/5 issues/6 issues/7 issues/8 issues/9 issues/10 issues/11 issues/12 issues/13 issues/14 issues/15 issues/16 issues/17 issues/18 issues/19 issues/20"},
	} {
		var got []string
		for _, r := range Parse(c.text) {
			got = append(got, r.Name)
		}
		if g := strings.Join(got, " "); g != c.want {
			t.Errorf("%q: got %s, want %s", c.text, g, c.want)
		}
	}
	// A rewrite touches only what is written.
	if got, n := Rewrite("#issues/1 to #issues/3", "issues/2", "issues/9"); n != 0 || got != "#issues/1 to #issues/3" {
		t.Errorf("rewrite: %d %q", n, got)
	}
}

func TestBareNumbers(t *testing.T) {
	for _, c := range []struct{ text, want string }{
		{"Duplicate: Brightline (#2) and Brightline Ltd (#18), again #2", "#2 #18"},
		{"Row #2 in leads and #issues/3 and #leads/4", ""},
		{"item#3, C#2, #3rd, `x`", ""},
		{"#4 to #14 in leads", "#4 #14"},
	} {
		if got := strings.Join(BareNumbers(c.text), " "); got != c.want {
			t.Errorf("%q: got %q, want %q", c.text, got, c.want)
		}
	}
}
