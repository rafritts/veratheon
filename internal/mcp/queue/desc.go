package queue

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/roster"
	"github.com/rafritts/veratheon-tyrant/internal/refs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// A queue's description says what done means; a cut that ends mid-word
// changes what it says: "done means … with a ver" left the vetters
// guessing. So it is shown whole where it is acted on, and cut
// only at a sentence end, with the call that shows it whole.

// takeDescBytes is how much of a description a take shows: every
// description fits, as descriptions are at most 2000 bytes and nearly all
// far less; past it the rest is named.
const takeDescBytes = 1536

// sentences is s cut at the last sentence end within n bytes, or at the
// last word end when no sentence ends that early. cut says something was
// left out.
func sentences(s string, n int) (string, bool) {
	s = strings.TrimSpace(s)
	if len(s) <= n {
		return s, false
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	head := s[:n]
	best, open := -1, 0
	for k := 0; k < len(head); k++ {
		switch head[k] {
		case '(':
			open++
		case ')':
			if open > 0 {
				open--
			}
		case '.', '!', '?', ';', '\n':
			// Not inside brackets: a cut at "(look the row up;" reads
			// as a broken line.
			if open == 0 && (k+1 == len(head) || head[k+1] == ' ' || head[k+1] == '\n') {
				best = k + 1
			}
		}
	}
	if best > n/3 {
		return strings.TrimSpace(head[:best]), true
	}
	if sp := strings.LastIndexAny(head, " \n"); sp > 0 {
		return strings.TrimSpace(head[:sp]) + " …", true
	}
	return head + "…", true
}

// takeDescription is a description as a take shows it: whole up to
// takeDescBytes, indented so it cannot pass for a line of the answer.
func takeDescription(name, desc string) string {
	d, cut := sentences(desc, takeDescBytes)
	s := fmt.Sprintf("done means (queue %s):\n%s\n", name, indent(d))
	if cut {
		s += fmt.Sprintf("    (%s more: %s shows it whole)\n", answer.Size(len(strings.TrimSpace(desc))-len(strings.TrimSuffix(d, " …"))), wholeCall(name))
	}
	return s
}

// readDoneMeans is the description as queue op=read shows it: whole,
// unless a take showed the caller it whole and it has not changed since
// (a bot reading a queue between takes was shown the same paragraph every
// time). It reads the take's record and writes nothing,
// so reading a queue never stands in for being shown it at a take.
func (s *session) readDoneMeans(ctx context.Context, whole bool) (string, error) {
	tx, q := s.tx, s.q
	if !whole && tx.Caller.ID != "" {
		seen, err := s.takeSeen(ctx)
		if err != nil {
			return "", err
		}
		if !seen.IsZero() && !q.DescribedAt.After(seen) {
			return fmt.Sprintf("done means: unchanged since your take at %s · %s shows it\n", clockOn(tx.Now, seen), wholeCall(q.Name)), nil
		}
	}
	return fmt.Sprintf("done means:\n%s\n", indent(strings.TrimSpace(q.Description))), nil
}

// shortDescription is a description on one line, cut at a sentence end
// within n bytes, naming the call that shows it whole when it is cut.
func shortDescription(name, desc string, n int) string {
	d, cut := sentences(strings.Join(strings.Fields(desc), " "), n)
	if cut {
		d += " (whole: queue op=read queue=" + name + ")"
	}
	return d
}

// plateDescription is shortDescription for the plate, where a taker
// decides what to do before any take: a cut keeps the references the cut
// part held ("(also #sales/vetting-checklist)"), up to four: the checklist
// a vetter had to follow was once named past the cut,
// and two vetters each spent a find on it. References written as a number
// in a table ("#14 in leads") are left out: they are not known to name
// anything until resolved.
func plateDescription(name, desc string, n int) string {
	flat := strings.Join(strings.Fields(desc), " ")
	d, cut := sentences(flat, n)
	if !cut {
		return d
	}
	shown := len(strings.TrimSuffix(d, " …"))
	var also []string
	for _, r := range refs.Parse(flat) {
		w := r.String()
		if r.In > 0 || r.Start < shown || strings.Contains(d, w) || slices.Contains(also, w) {
			continue
		}
		if len(also) == 4 {
			break
		}
		also = append(also, w)
	}
	if len(also) > 0 {
		d += " (also " + strings.Join(also, ", ") + ")"
	}
	return d + " (whole: queue op=read queue=" + name + ")"
}

// lastAdded is when an empty queue last had work and how much it ever
// had: "last added 11:06 UTC by @sweeper, 13 in all". Without it, a bot
// finding a queue empty could not tell a drained queue from one
// nobody had fed.
func lastAdded(ctx context.Context, tx *workspace.Tx, people *roster.People, name string) (string, error) {
	l, err := store.LastAdded(ctx, tx.Conn, name)
	if err != nil {
		return "", err
	}
	if l.Total == 0 && l.At.IsZero() {
		return "nothing has ever been added", nil
	}
	if l.At.IsZero() {
		return fmt.Sprintf("%d added in all, none still kept", l.Total), nil
	}
	who := people.Who(tx, l.By)
	if who != "you" {
		who = "@" + who
	}
	return fmt.Sprintf("last added %s by %s, %d in all", clockOn(tx.Now, l.At), who, l.Total), nil
}
