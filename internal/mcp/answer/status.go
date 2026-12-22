package answer

import "strings"

const (
	blockTop    = "── veratheon ───────────────────────────────────"
	blockBottom = "────────────────────────────────────────────────"
)

// Status is the block that ends every call that changed something. It is
// deterministic text written for a model to read. A bot does not get to skip
// it, because building on a change it has not looked at is the expensive
// mistake.
type Status struct {
	// Did is what changed, in workspace terms, and the new version:
	// "note edit  finance/reports/q3-summary  (version 7)".
	Did string
	// Where is the area it landed in and the custodian of that folder or
	// table: "area finance-reports · custodian finance-bot".
	Where string
	// Changed is what is different now, in proportion to the change.
	Changed string
	// Checked names everything the service looked at and what it found.
	// Build it with Checks. It is never left empty.
	Checked Checks
	// Override says the change was allowed by the caller's rank where no
	// Grant would have allowed it, as the audit trail records it. Empty
	// for a change a Grant, custody or a home folder allowed.
	Override string
	// Recent is anyone else who changed the same thing in the last five
	// minutes. Empty when there is nobody, and then the line is left out.
	Recent string
	// Undo is the call that reverses this change. Nil only for a change
	// that cannot be reversed, in which case the block says so.
	Undo *Call
	// NoUndo says why there is no undo call, when Undo is nil and the
	// reason is worth more than "cannot be undone": the call that would
	// reverse it does not exist yet, say.
	NoUndo string
	// UndoNote follows the undo call in brackets: when the caller may make
	// it, which is not plain from the call alone.
	UndoNote string
}

// Checks is the checked: line, built one check at a time so that a check
// that found nothing still says it ran.
type Checks []string

// Add records one check: Add("Rules", "2 checked, ok").
func (c *Checks) Add(what, found string) {
	if found == "" {
		return // nothing to say: a check that found nothing is not shown
	}
	*c = append(*c, what+": "+found)
}

func (s *Status) render(next []Call) string {
	var b strings.Builder
	line := func(label, value string) {
		if value == "" {
			return
		}
		b.WriteString("  ")
		b.WriteString(label)
		b.WriteString(strings.Repeat(" ", 12-len(label)))
		b.WriteString(value)
		b.WriteByte('\n')
	}

	checked := strings.Join(s.Checked, " · ")
	if checked == "" {
		// A verb that forgot its checks must not look like a clean result.
		checked = "nothing was checked for this change"
	}
	undo := "this change cannot be undone"
	switch {
	case s.Undo != nil:
		undo = s.Undo.String()
		if s.UndoNote != "" {
			undo += "  (" + s.UndoNote + ")"
		}
	case s.NoUndo != "":
		undo = s.NoUndo
	}

	b.WriteString(blockTop)
	b.WriteByte('\n')
	line("did:", s.Did)
	line("where:", s.Where)
	line("changed:", s.Changed)
	line("checked:", checked)
	line("by rank:", s.Override)
	line("recent:", s.Recent)
	line("undo:", undo)
	ready, shapes := splitCalls(next)
	line("next:", joinCalls(ready))
	if len(shapes) > 0 {
		line("fill in:", joinCalls(shapes)+fillHint)
	}
	b.WriteString(blockBottom)
	return b.String()
}
