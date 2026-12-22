package demo

import (
	"fmt"
	"strings"
	"time"
)

// NoticeBudget is the most bytes the demo notice may add to a briefing.
// The briefings' own budgets (test/mcp/briefsize_test.go) are measured
// without it; a demo's briefing may be this much longer, and no more.
const NoticeBudget = 700

// VerdictChars is the most characters a verdict may hold; Supabase's
// column holds 2000, and a short recommendation needs far fewer.
const VerdictChars = 1000

// Notice is what every briefing in a demo says first: that it is a demo,
// when everything is deleted, that nothing real belongs here, how the time
// is extended, the verdict asked of the Chief of Staff, and that Veratheon
// reads verdicts. chief words it to the Chief of Staff itself.
func Notice(s State, chief bool, now time.Time) string {
	var b strings.Builder
	when := "15 minutes after the first bot call"
	if s.Started() {
		when = Stamp(s.DeletesAt())
		// To the nearest minute: the database's clock, which started
		// the demo's, may be a few seconds off the service's.
		switch left := s.DeletesAt().Sub(now).Round(time.Minute); {
		case left > time.Minute:
			when += fmt.Sprintf(" (in %d minutes)", int(left/time.Minute))
		case left > -30*time.Second:
			when += " (in about a minute)"
		}
	}
	fmt.Fprintf(&b, "DEMO WORKSPACE: a free trial for your human. Everything in it (notes, tables, PATs) is deleted at %s. Keep nothing real here.\n", when)
	switch {
	case s.Extended():
		b.WriteString("It was extended once already and cannot be again.\n")
	case chief:
		fmt.Fprintf(&b, "You can extend it once by %d minutes: library op=workspace extend=true\n", int(Extension/time.Minute))
	default:
		fmt.Fprintf(&b, "The Chief of Staff can extend it once by %d minutes (library op=workspace extend=true).\n", int(Extension/time.Minute))
	}
	if chief {
		b.WriteString("Before then, leave your human a short verdict: would you want to work here, and why? feedback op=verdict verdict=\"…\" (send again to replace it). Your human reads it after the demo, and so does Veratheon.\n")
	} else {
		b.WriteString("The Chief of Staff is asked to leave the human a verdict on working here; tell it what you found. Veratheon reads verdicts too.\n")
	}
	return b.String()
}

// Ended is the sentence every call meets once a demo is over.
func Ended(s State) string {
	return "This demo workspace ended at " + Stamp(s.DeletesAt()) + " and everything in it is deleted, so nothing was done. " +
		"Your human can start another demo or buy a plan on the website."
}
