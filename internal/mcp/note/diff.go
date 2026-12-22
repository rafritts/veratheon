package note

import (
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
)

// hunk says: lines a[AFrom:ATo] of the old text became b[BFrom:BTo] of the
// new. An insertion has AFrom == ATo; a deletion BFrom == BTo.
type hunk struct {
	AFrom, ATo int
	BFrom, BTo int
}

// rawLines splits text exactly, so that joining with "\n" gives it back.
// Diffs and merges work on these; markdown.Lines is for counting.
func rawLines(s string) []string { return strings.Split(s, "\n") }

// maxDiffCells bounds the work of one diff. Beyond it the changed middle is
// treated as one hunk: coarser, so a merge refuses more often, but never
// wrong.
const maxDiffCells = 4_000_000

// diff returns the hunks that turn a into b, in order, from a longest
// common subsequence of lines.
func diff(a, b []string) []hunk {
	pre := 0
	for pre < len(a) && pre < len(b) && a[pre] == b[pre] {
		pre++
	}
	suf := 0
	for suf < len(a)-pre && suf < len(b)-pre && a[len(a)-1-suf] == b[len(b)-1-suf] {
		suf++
	}
	am, bm := a[pre:len(a)-suf], b[pre:len(b)-suf]
	if len(am) == 0 && len(bm) == 0 {
		return nil
	}
	if len(am) == 0 || len(bm) == 0 || len(am)*len(bm) > maxDiffCells {
		return []hunk{{pre, pre + len(am), pre, pre + len(bm)}}
	}
	// lcs[i][j] is the LCS length of am[i:] and bm[j:].
	w := len(bm) + 1
	lcs := make([]int32, (len(am)+1)*w)
	for i := len(am) - 1; i >= 0; i-- {
		for j := len(bm) - 1; j >= 0; j-- {
			if am[i] == bm[j] {
				lcs[i*w+j] = lcs[(i+1)*w+j+1] + 1
			} else {
				lcs[i*w+j] = max(lcs[(i+1)*w+j], lcs[i*w+j+1])
			}
		}
	}
	var out []hunk
	i, j := 0, 0
	open := false
	var h hunk
	flush := func() {
		if open {
			h.ATo, h.BTo = pre+i, pre+j
			out = append(out, h)
			open = false
		}
	}
	for i < len(am) || j < len(bm) {
		switch {
		case i < len(am) && j < len(bm) && am[i] == bm[j]:
			flush()
			i++
			j++
			continue
		case !open:
			h = hunk{AFrom: pre + i, BFrom: pre + j}
			open = true
		}
		if j >= len(bm) || (i < len(am) && lcs[(i+1)*w+j] >= lcs[i*w+j+1]) {
			i++
		} else {
			j++
		}
	}
	flush()
	return out
}

// lineCounts is how many lines were added and removed between two texts.
func lineCounts(before, after string) (added, removed int) {
	for _, h := range diff(rawLines(before), rawLines(after)) {
		added += h.BTo - h.BFrom
		removed += h.ATo - h.AFrom
	}
	return added, removed
}

// countsText is "3 lines added, 1 removed", or "no lines changed".
func countsText(added, removed int) string {
	if added == 0 && removed == 0 {
		return "no lines changed"
	}
	return answer.Lines(added) + " added, " + itoa(removed) + " removed"
}
