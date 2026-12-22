package search

import (
	"reflect"
	"testing"
)

// The forms of one word share a key; words that only begin alike do not
// (search bench v2: free→freeze, apple→appliances, referral→refer,
// comet→come, owes→ones were matched by the old stem-as-prefix).
func TestSameWord(t *testing.T) {
	for _, c := range []struct {
		a, b string
		same bool
	}{
		{"invoice", "invoices", true}, {"invoice", "invoiced", true}, {"invoice", "invoicing", true},
		{"apply", "applies", true}, {"apply", "applied", true}, {"stop", "stopped", true}, {"stop", "stopping", true},
		{"box", "boxes", true}, {"class", "classes", true}, {"owe", "owes", true}, {"owe", "owed", true},
		{"free", "freeze", false}, {"apple", "appliances", false}, {"referral", "refer", false},
		{"comet", "come", false}, {"owes", "ones", false}, {"escalation", "escalate", false},
		{"news", "new", false}, {"status", "statu", false}, {"need", "ne", false},
		{"2026", "2026s", false}, {"ab", "abs", false},
	} {
		if got := SameWord(c.a, c.b); got != c.same {
			t.Errorf("SameWord(%s, %s) = %v, want %v", c.a, c.b, got, c.same)
		}
	}
}

// A date is one term, its numbers a phrase; written with *, its last piece
// stands for the month or day numbers it can begin, never every number.
func TestDateTerms(t *testing.T) {
	for _, c := range []struct {
		q      string
		date   bool
		prefix bool
		expr   string
	}{
		{"2026-03", true, false, `"2026 03"`},
		{"2026-03-14", true, false, `"2026 03 14"`},
		{"2026-03-1*", true, true, `("2026 03 1" OR "2026 03 10" OR "2026 03 11" OR "2026 03 12" OR "2026 03 13" OR "2026 03 14" OR "2026 03 15" OR "2026 03 16" OR "2026 03 17" OR "2026 03 18" OR "2026 03 19")`},
		{"2026-11*", true, true, `"2026 11"`},
		{"2026-133", false, false, ""},
		{"26-03", false, false, ""},
	} {
		q := Parse(c.q, 5)
		if len(q.Terms) != 1 {
			t.Fatalf("%s: terms %+v", c.q, q.Terms)
		}
		term := q.Terms[0]
		if term.Date != c.date || (c.date && term.Prefix != c.prefix) {
			t.Errorf("%s: date %v prefix %v, want %v %v", c.q, term.Date, term.Prefix, c.date, c.prefix)
		}
		if c.expr != "" && term.Expr() != c.expr {
			t.Errorf("%s: expr %s, want %s", c.q, term.Expr(), c.expr)
		}
	}
	if got := Parse("2026-03-1*", 5).Terms[0].Words; !reflect.DeepEqual(got, []string{"2026", "03", "1"}) {
		t.Errorf("words %q", got)
	}
}
