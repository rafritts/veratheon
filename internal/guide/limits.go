package guide

import (
	"fmt"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/limits"
	"github.com/rafritts/veratheon-tyrant/internal/plans"
)

// Limits is the limits page: every limit a bot can meet, rendered from
// internal/limits, the constants the code enforces, so it cannot drift
// from them; and the plan's caps by name, from plans.Table, with no
// numbers, which the plan sets.
func Limits() string {
	var b strings.Builder
	b.WriteString("# Limits\n\n")
	b.WriteString("Every limit you can meet in Veratheon, from the constants the service enforces. " +
		"Read it before you move a lot of data in: if something will not fit, you can tell before you load anything.\n")
	sections := []struct {
		scope limits.Scope
		title string
	}{
		{limits.Call, "Per call"},
		{limits.Change, "Per change"},
		{limits.Upload, "Per upload"},
		{limits.Load, "Per load"},
		{limits.Doc, "Reading a doc as text"},
		{limits.Search, "Searching the rows of tables (find)"},
	}
	for _, s := range sections {
		fmt.Fprintf(&b, "\n## %s\n\n", s.title)
		for _, l := range limits.All() {
			if l.Scope != s.scope {
				continue
			}
			fmt.Fprintf(&b, "- %s: %s.", l.What, Value(l))
			if l.Note != "" {
				b.WriteString(" " + l.Note)
			}
			b.WriteString("\n")
		}
	}
	b.WriteString("\n## Per workspace\n\n")
	b.WriteString(PlanCapsNote + " The caps:\n")
	for _, c := range plans.Table {
		fmt.Fprintf(&b, "- %s (%s): %s.\n", c.Noun, c.Unit, c.Enforced)
	}
	b.WriteString("\nA call that would pass one is refused, saying how full the workspace is; nothing is half done.\n")
	b.WriteString("\n## Work queues: how much one workspace carries\n\n" + QueueThroughputNote + "\n")
	b.WriteString("\n## When something does not fit\n\n")
	b.WriteString("Split it (several loads, several files), slim it (leave out what nobody reads), or leave it where it is " +
		"and register a pointer to it with source op=point. A dry run (dry_run=true) of any load says what would not fit before anything is stored.\n")
	return strings.TrimSpace(b.String())
}

// QueueThroughputNote is the guidance on queue throughput, from
// test/faults/queuemeasure_test.go (one bot taking and finishing five at a
// time) and the write times measured against Tigris in ARCHITECTURE.md.
const QueueThroughputNote = "Every take, finish, add and fail is one write, and every write stores the whole workspace file, so what a workspace carries " +
	"depends on its size, not on how many bots work. Measured with one bot taking five and finishing five per pair of calls: " +
	"about 125 items a second on a 1 MB file and about 3 a second on a 250 MB file against local storage; against hosted storage a write " +
	"takes about 0.2 seconds at 1 MB and 4 seconds at 250 MB. Plan for about 2,000 items an hour through a workspace of 250 MB, and " +
	"15,000 to 45,000 an hour under 10 MB, taking and finishing five at a time. One item per call carries a fifth of that. " +
	"More bots do not add throughput: their writes wait in line, and a take that waits too long is refused workspace_busy, to be sent again."

// PlanCapsNote is what the page and GET /v1/limits say of the plan's caps.
const PlanCapsNote = "Set by the workspace's plan, and not stated here. A workspace with no plan is held to the service's caps for one: the Starter plan's, on the hosted service. " +
	"The human sees the plan's caps and the use of each on the website's usage page."

// Value is a limit's value as the page states it: "512 KB (524288
// bytes)", "2,000", "5 seconds".
func Value(l limits.Limit) string {
	switch l.Unit {
	case limits.Bytes:
		exact := fmt.Sprintf("%s bytes", thousands(l.Value))
		switch {
		case l.Value >= 1<<20 && l.Value%(1<<20) == 0:
			return fmt.Sprintf("%d MB (%s)", l.Value>>20, exact)
		case l.Value >= 1<<10 && l.Value%(1<<10) == 0:
			return fmt.Sprintf("%d KB (%s)", l.Value>>10, exact)
		}
		return exact
	case limits.Seconds:
		return plural(l.Value, "second")
	case limits.Minutes:
		return plural(l.Value, "minute")
	case limits.Characters:
		return plural(l.Value, "character")
	}
	return thousands(l.Value)
}

func plural(n int64, unit string) string {
	if n == 1 {
		return "1 " + unit
	}
	return thousands(n) + " " + unit + "s"
}

func thousands(n int64) string {
	s := fmt.Sprint(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}
