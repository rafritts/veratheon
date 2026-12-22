package refs

import "testing"

func TestHint(t *testing.T) {
	cases := []struct {
		ref     string
		what    What
		nearest []string
		want    string
	}{
		{"#issues", Missing, nil, "an issue is linked as #issues/<n>; the issue list is not"},
		{"#Issues", Missing, nil, "an issue is linked as #issues/<n>; the issue list is not"},
		// The forms come before a near name, which would only mislead.
		{"#issues", Missing, []string{"#general/issues"}, "an issue is linked as #issues/<n>; the issue list is not"},
		{"#queues", Missing, nil, "a queue is linked as #queues/<name> and an item as #queues/<name>/<n>; the queue list is not"},
		{"#finance/q4-sumary", Missing, []string{"#finance/q4-summary"}, "nearest: #finance/q4-summary"},
		{"#nothing", Missing, nil, ""},
		// A table called issues is what #issues names, and needs no hint.
		{"#issues", Table, nil, ""},
		{"@issues", Missing, nil, ""},
	}
	for _, c := range cases {
		r, ok := ParseOne(c.ref)
		if !ok {
			t.Fatalf("%s does not parse", c.ref)
		}
		if got := (Target{Ref: r, What: c.what, Nearest: c.nearest}).Hint(); got != c.want {
			t.Errorf("%s: %q, want %q", c.ref, got, c.want)
		}
	}
}
