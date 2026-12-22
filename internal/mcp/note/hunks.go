package note

// DiffLine is one line of a unified diff hunk. Old and New are the line's
// 1-based numbers in the old and new text; 0 where it has none (an added
// line has no Old, a removed line no New).
type DiffLine struct {
	Kind     byte // ' ' context, '-' removed, '+' added
	Text     string
	Old, New int
}

// DiffHunk is one hunk of a unified diff: the ranges it spans in each text,
// as diff -u counts them, and its lines.
type DiffHunk struct {
	OldFrom, OldCount int
	NewFrom, NewCount int
	Lines             []DiffLine
}

// Hunks is the unified diff from before to after as data, for a door that
// shows it rather than prints it. It is the same diff note op=diff renders.
func Hunks(before, after string) []DiffHunk {
	return hunksOf(rawLines(before), rawLines(after))
}

// LineCounts is how many lines were added and removed between two texts,
// counted as a version's history line counts them.
func LineCounts(before, after string) (added, removed int) { return lineCounts(before, after) }

// hunksOf groups the changes between a and b into hunks with diffContext
// unchanged lines around each, joining hunks closer than twice that, as
// diff -u does.
func hunksOf(a, b []string) []DiffHunk {
	hs := diff(a, b)
	var out []DiffHunk
	for i := 0; i < len(hs); {
		j := i
		for j+1 < len(hs) && hs[j+1].AFrom-hs[j].ATo <= 2*diffContext {
			j++
		}
		aFrom := max(0, hs[i].AFrom-diffContext)
		aTo := min(len(a), hs[j].ATo+diffContext)
		bFrom := hs[i].BFrom - (hs[i].AFrom - aFrom)
		bTo := hs[j].BTo + (aTo - hs[j].ATo)
		h := DiffHunk{OldFrom: spanStart(aFrom, aTo), OldCount: aTo - aFrom, NewFrom: spanStart(bFrom, bTo), NewCount: bTo - bFrom}
		pos, npos := aFrom, bFrom
		context := func(until int) {
			for ; pos < until; pos, npos = pos+1, npos+1 {
				h.Lines = append(h.Lines, DiffLine{Kind: ' ', Text: a[pos], Old: pos + 1, New: npos + 1})
			}
		}
		for k := i; k <= j; k++ {
			c := hs[k]
			context(c.AFrom)
			for p := c.AFrom; p < c.ATo; p++ {
				h.Lines = append(h.Lines, DiffLine{Kind: '-', Text: a[p], Old: p + 1})
			}
			for p := c.BFrom; p < c.BTo; p++ {
				h.Lines = append(h.Lines, DiffLine{Kind: '+', Text: b[p], New: p + 1})
			}
			pos, npos = c.ATo, c.BTo
		}
		context(aTo)
		out = append(out, h)
		i = j + 1
	}
	return out
}

// spanStart is where a unified diff range starts: 1-based, and for an
// empty range the line before it, as diff -u does.
func spanStart(from, to int) int {
	if to == from {
		return from
	}
	return from + 1
}
