package record

import (
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/rafritts/veratheon-tyrant/internal/limits"
)

// The rows of a result are shown as a compact aligned table of the short
// columns, with each long value written in full on its own line under its
// row. The answer is held to a byte budget, not a width per value: text is
// shown whole while the answer fits, and only past that are the longest
// values cut, evenly, with the rows and columns cut named and the call
// that reads them in full. A column the statement names is never left out;
// one that came only from a * may be folded away for width, and the answer
// names it.
const (
	// MaxAnswerBytes is the most text a record answer may be.
	MaxAnswerBytes = limits.AnswerBytes
	// cellRunes is the widest a value may be and still sit in the grid;
	// a column with a wider value is written under each row.
	cellRunes = 40
	gridWidth = 160
	// longTextBytes is the most long-value text one answer carries.
	longTextBytes = 16 << 10
	// minCutBytes is the shortest a cut value is held to; below it fewer
	// rows are shown instead.
	minCutBytes = 120
)

// rowsView is what renderRows needs to know about where the rows came
// from: the statement, for which columns it named and for the call that
// reads cut values in full, and whether the rows are a read's.
type rowsView struct {
	st   *statement
	read bool
}

type gridOut struct {
	text        string
	rowsShown   int
	folded      []string // columns of a * left out for width
	cut         cutValues
	cutByBudget bool
}

// grid renders up to len(rows) rows within budget bytes.
func grid(cols []string, rows [][]any, budget int, v rowsView) gridOut {
	var g gridOut
	if len(cols) == 0 {
		return g
	}
	cells := make([][]string, len(rows))
	numeric := make([]bool, len(cols))
	long := make([]bool, len(cols))
	for c := range cols {
		numeric[c] = true
		long[c] = utf8.RuneCountInString(cols[c]) > cellRunes
	}
	for r, row := range rows {
		cells[r] = make([]string, len(cols))
		for c := range cols {
			var val any
			if c < len(row) {
				val = row[c]
			}
			if s, ok := val.(string); ok && len(s) > budget {
				val = s[:budget] // never more than the answer could show
			}
			s, _ := cell(val, 1<<30)
			switch val.(type) {
			case int64, float64, nil:
			default:
				numeric[c] = false
			}
			if utf8.RuneCountInString(s) > cellRunes {
				long[c] = true
			}
			cells[r][c] = s
		}
	}
	isNamed := named(v.st, cols)
	// The grid holds the short columns up to the width; a named column
	// past it goes under the row with the long ones, a * column is folded.
	var inGrid, under []int
	widths := make([]int, len(cols))
	total := 0
	for c := range cols {
		if long[c] {
			under = append(under, c)
			continue
		}
		w := utf8.RuneCountInString(cols[c])
		for r := range cells {
			w = max(w, utf8.RuneCountInString(cells[r][c]))
		}
		if len(inGrid) > 0 && total+w+3 > gridWidth {
			if isNamed[c] {
				under = append(under, c)
			} else {
				g.folded = append(g.folded, cols[c])
			}
			continue
		}
		widths[c] = w
		total += w + 3
		inGrid = append(inGrid, c)
	}
	line := func(vals []string, r int) string {
		if len(inGrid) == 0 {
			return "row " + itoa(r+1)
		}
		var b strings.Builder
		for k, c := range inGrid {
			if k > 0 {
				b.WriteString(" │ ")
			}
			pad := strings.Repeat(" ", widths[c]-utf8.RuneCountInString(vals[c]))
			if numeric[c] {
				b.WriteString(pad + vals[c])
			} else {
				b.WriteString(vals[c] + pad)
			}
		}
		return strings.TrimRight(b.String(), " ")
	}
	var b strings.Builder
	if len(under) > 0 {
		names := make([]string, len(under))
		for k, c := range under {
			names[k] = cols[c]
		}
		b.WriteString("under each row, in full: " + strings.Join(names, ", "))
	}
	if len(inGrid) > 0 {
		if b.Len() > 0 {
			b.WriteByte('\n')
		}
		b.WriteString(line(cols, 0))
		b.WriteByte('\n')
		rule := make([]string, len(inGrid))
		for k, c := range inGrid {
			rule[k] = strings.Repeat("─", widths[c])
		}
		b.WriteString(strings.Join(rule, "─┼─"))
	}

	// How much long text fits: the budget less the grid lines and the
	// labels, held to longTextBytes; the longest values are cut evenly to
	// fit, but never below minCutBytes, where fewer rows are shown instead.
	fixed := b.Len() + 300
	var sizes []int
	for r := range cells {
		fixed += len(line(cells[r], r)) + 1
		for _, c := range under {
			fixed += len(cols[c]) + 9
			sizes = append(sizes, len(cells[r][c]))
		}
	}
	limit := evenCut(sizes, min(budget-fixed, longTextBytes))
	if limit >= 0 && limit < minCutBytes {
		limit = minCutBytes
	}
	for r := range cells {
		var rb strings.Builder
		rb.WriteByte('\n')
		rb.WriteString(line(cells[r], r))
		for _, c := range under {
			s := cells[r][c]
			if limit >= 0 && len(s) > limit {
				g.cut.add(r, cols[c], len(s))
				s = cutBytes(s, limit) + "…"
			}
			rb.WriteString("\n      " + cols[c] + ": " + s)
		}
		if b.Len()+rb.Len() > budget && g.rowsShown > 0 {
			g.cutByBudget = true
			g.cut.dropFrom(r)
			break
		}
		b.WriteString(rb.String())
		g.rowsShown++
	}
	g.cut.limit = limit
	g.text = strings.TrimPrefix(b.String(), "\n")
	return g
}

// evenCut is the length every value longer than it is cut to so that the
// sizes sum to at most room; -1 when they fit whole.
func evenCut(sizes []int, room int) int {
	sum := 0
	for _, s := range sizes {
		sum += s
	}
	if sum <= room {
		return -1
	}
	if room <= 0 || len(sizes) == 0 {
		return 0
	}
	sorted := append([]int(nil), sizes...)
	sort.Ints(sorted)
	left := room
	for i, s := range sorted {
		n := len(sorted) - i
		if s*n > left {
			return left / n
		}
		left -= s
	}
	return -1
}

// cutBytes is s cut to at most n bytes on a character boundary.
func cutBytes(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

// renderSelect is the body of a result answer: the honest first line, the
// columns, the profile of a large result, the rows that fit and what was
// left out. It cuts s.rows to the rows it shows.
func renderSelect(s *selected) string {
	prof := s.prof.render()
	cols := s.columnsLine()
	if len(cols) > 2000 {
		cols, _ = shorten(cols, 2000)
	}
	// The first line can grow by the call for the rest once rows are cut.
	fixed := len(s.firstLine()) + maxEmbedded + 100 + len(cols) + len(prof) + 1000
	text, notes, shown := renderRows(s.cols, s.rows, MaxAnswerBytes-fixed, rowsView{st: &s.st, read: true})
	s.rows = s.rows[:shown]
	parts := []string{s.firstLine()}
	if cols != "" {
		parts = append(parts, cols)
	}
	if prof != "" {
		parts = append(parts, prof)
	}
	if len(s.rows) > 0 {
		parts = append(parts, text)
	}
	if len(notes) > 0 {
		parts = append(parts, strings.Join(notes, "\n"))
	}
	return strings.Join(parts, "\n\n")
}

// renderRows shows rows within budget bytes: one value per line, in full,
// for a result of fullRowsMax rows or fewer, and the grid past that. It
// returns the text, the notes on what was cut or left out, and how many
// rows it shows.
func renderRows(cols []string, rows [][]any, budget int, v rowsView) (string, []string, int) {
	if len(rows) > 0 && len(rows) <= fullRowsMax {
		if f, ok := full(cols, rows, budget); ok {
			var notes []string
			if n := f.note(); n != "" {
				notes = append(notes, n)
			}
			return f.text, notes, f.rowsShown
		}
	}
	g := grid(cols, rows, budget, v)
	var notes []string
	if n := g.cut.note(cols, rows, v); n != "" {
		notes = append(notes, n)
	}
	if len(g.folded) > 0 {
		h := g.folded
		more := ""
		if len(h) > 8 {
			more = " and " + plural(len(h)-8, "more")
			h = h[:8]
		}
		notes = append(notes, plural(len(g.folded), "column")+" of the * not shown for width ("+strings.Join(h, ", ")+more+
			"): name the ones you need in the select list; a column you name is always shown")
	}
	if g.cutByBudget {
		notes = append(notes, "only "+plural(g.rowsShown, "row")+" fit in one answer")
	}
	return g.text, notes, g.rowsShown
}

func itoa(n int) string { return count(int64(n)) }
