package comment

import (
	"context"
	"database/sql"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/markdown"
)

// Drift is what became of the lines a thread is anchored on.
type Drift struct {
	Anchored int // the version the thread was anchored at
	Current  int // the item's version now; 0 when it is gone
	// Same: the anchored lines read the same now, at the same place.
	Same bool
	// MovedFrom..MovedTo: the anchored lines are still there, unchanged,
	// at other line numbers. 0 when they did not move.
	MovedFrom, MovedTo int
	// Changed: the anchored lines are no longer in the item as they were.
	Changed bool
	Quoted  []string // the anchored lines, at Anchored
	Now     []string // the same line numbers now, fetched fresh
	NowFrom int      // the first line of Now
	NowTo   int
}

// driftOf compares a line anchor with the note, or the doc's text, as it
// is now. It is read fresh every time: a comment stores the passage only
// to say whether it changed, never to show in place of what is there now.
func driftOf(ctx context.Context, conn *sql.Conn, a Anchor) (Drift, error) {
	d := Drift{Anchored: a.Version, Quoted: strings.Split(a.Quoted, "\n")}
	n, found, err := readItem(ctx, conn, a.Kind, a.Name)
	if err != nil {
		return Drift{}, err
	}
	if !found {
		d.Changed = true
		return d, nil
	}
	d.Current = n.version
	lines := markdown.Lines(n.text)
	if a.From <= len(lines) {
		d.NowFrom, d.NowTo = a.From, min(a.To, len(lines))
		d.Now = lines[d.NowFrom-1 : d.NowTo]
	}
	if equal(d.Now, d.Quoted) {
		d.Same = true
		return d, nil
	}
	if at := find(lines, d.Quoted); at > 0 {
		d.MovedFrom, d.MovedTo = at, at+len(d.Quoted)-1
		return d, nil
	}
	d.Changed = true
	return d, nil
}

func equal(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// find returns the first line (1-based) at which block starts in lines, 0
// when it is not there.
func find(lines, block []string) int {
	if len(block) == 0 {
		return 0
	}
	for i := 0; i+len(block) <= len(lines); i++ {
		if equal(lines[i:i+len(block)], block) {
			return i + 1
		}
	}
	return 0
}

// Summary says in one line what became of the anchored lines.
func (d Drift) Summary(a Anchor) string {
	lr := lineRange(a.From, a.To)
	switch {
	case d.Current == 0:
		return "anchored at version " + itoa(d.Anchored) + " of " + a.Name + ", which is no longer there (moved or removed)"
	case d.Current == d.Anchored:
		return "anchored at version " + itoa(d.Anchored) + ", which is still current"
	case d.Same:
		return "anchored at version " + itoa(d.Anchored) + "; the note is now at version " + itoa(d.Current) + ", and lines " + lr + " are unchanged"
	case d.MovedFrom > 0:
		return "anchored at version " + itoa(d.Anchored) + "; the note is now at version " + itoa(d.Current) +
			", and those lines are unchanged but now at " + lineRange(d.MovedFrom, d.MovedTo)
	}
	return "anchored at version " + itoa(d.Anchored) + "; the note is now at version " + itoa(d.Current) + ", and these lines changed"
}

func lineRange(from, to int) string {
	if from == to {
		return "L" + itoa(from)
	}
	return "L" + itoa(from) + "-" + itoa(to)
}

// linesWords is "line 3" or "lines 4-6".
func linesWords(from, to int) string {
	if from == to {
		return "line " + itoa(from)
	}
	return "lines " + itoa(from) + "-" + itoa(to)
}
