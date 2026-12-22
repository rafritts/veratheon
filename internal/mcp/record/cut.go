package record

import (
	"strconv"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/sqlquote"
)

// cutValues records which long values a grid cut to fit one answer, so
// the answer can name each one and give the call that reads them whole.
type cutValues struct {
	rows    []int    // row indexes, in order, once each
	cols    []string // columns, in order, once each
	longest int      // bytes of the longest value cut
	limit   int      // the length they were cut to
}

func (c *cutValues) add(r int, col string, size int) {
	if len(c.rows) == 0 || c.rows[len(c.rows)-1] != r {
		c.rows = append(c.rows, r)
	}
	seen := false
	for _, x := range c.cols {
		seen = seen || x == col
	}
	if !seen {
		c.cols = append(c.cols, col)
	}
	c.longest = max(c.longest, size)
}

// dropFrom forgets the cuts of rows not shown after all.
func (c *cutValues) dropFrom(r int) {
	for k, x := range c.rows {
		if x >= r {
			c.rows = c.rows[:k]
			return
		}
	}
}

// note says exactly which values were cut and how to read them in full:
// by the result's key when it has one, as a ready call on a read.
func (c cutValues) note(cols []string, rows [][]any, v rowsView) string {
	if len(c.rows) == 0 {
		return ""
	}
	s := plural(len(c.rows), "row") + " had long values cut evenly to fit one answer (each to " + count(int64(c.limit)) +
		" of up to " + count(int64(c.longest)) + " bytes; " + strings.Join(c.cols, ", ") + "): "
	key := keyColumn(cols, rows)
	if key < 0 {
		var nums []string
		for _, r := range c.rows {
			nums = append(nums, itoa(r+1))
		}
		s += "rows " + clipJoin(nums) + " of this result. Read them in full with a where that keeps 5 rows or fewer, which shows every value whole"
		return s
	}
	var ids []string
	for _, r := range c.rows {
		lit, _ := sqlLiteral(rows[r][key])
		ids = append(ids, lit)
	}
	s += cols[key] + " " + clipJoin(ids) + "."
	if !v.read || v.st == nil || !countable(*v.st) {
		return s + " Read them in full with a select WHERE " + sqlquote.Name(cols[key]) + " IN (…)"
	}
	one, ok := oneLineSQL(*v.st)
	if !ok {
		return s + " Read them in full with WHERE " + sqlquote.Name(cols[key]) + " IN (…)"
	}
	var pick []string
	pick = append(pick, sqlquote.Name(cols[key]))
	for _, x := range c.cols {
		pick = append(pick, sqlquote.Name(x))
	}
	first := ""
	if len(ids) > fullRowsMax {
		ids, first = ids[:fullRowsMax], " (the first "+itoa(fullRowsMax)+")"
	}
	q := "SELECT " + strings.Join(pick, ", ") + " FROM (" + one + ") WHERE " + sqlquote.Name(cols[key]) + " IN (" + strings.Join(ids, ", ") + ")"
	return s + " Read them in full" + first + ": record op=sql sql=" + strconv.Quote(q)
}

// keyColumn is the column that tells the rows apart, for naming them: id
// or rowid when present, else the first column whose shown values are
// distinct whole numbers or short texts; -1 when none does.
func keyColumn(cols []string, rows [][]any) int {
	for k, c := range cols {
		if l := strings.ToLower(c); (l == "id" || l == "rowid") && distinctKeys(rows, k) {
			return k
		}
	}
	if len(cols) > 0 && distinctKeys(rows, 0) {
		return 0
	}
	return -1
}

func distinctKeys(rows [][]any, k int) bool {
	seen := map[string]bool{}
	for _, r := range rows {
		if k >= len(r) {
			return false
		}
		lit, ok := sqlLiteral(r[k])
		if !ok || lit == "NULL" || seen[lit] {
			return false
		}
		seen[lit] = true
	}
	return true
}

func clipJoin(xs []string) string {
	if len(xs) > 12 {
		return strings.Join(xs[:12], ", ") + " and " + itoa(len(xs)-12) + " more"
	}
	return strings.Join(xs, ", ")
}
