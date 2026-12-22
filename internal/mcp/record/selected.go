package record

import (
	"context"
	"fmt"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
)

// selected is one query's result as the answer shows it.
type selected struct {
	st      statement
	cols    []string
	types   []string
	rows    [][]any // the rows shown
	total   int64   // the exact number of rows the query returns
	atLeast bool    // total is only a lower bound: the query could not be counted on its own
	reads   []string
	prof    profile
	// page is how many rows the call for the next ones asks for: rows=
	// when it was sent, else as many as this answer shows.
	page int
	fit  bool
}

// fitAll is the keep of a call that sent no rows=: a result of at most
// maxRows rows is read whole, and the answer's budget decides how many it
// shows; a larger one shows its first defaultRows and a profile.
const fitAll = -1

// countable reports whether the statement can be put inside a query of
// ours (to count it, profile it), which needs a SELECT, VALUES or WITH
// whose parentheses close.
func countable(st statement) bool {
	if len(st.toks) == 0 || !st.balanced() {
		return false
	}
	switch st.toks[0].upper() {
	case "SELECT", "VALUES", "WITH":
		return true
	}
	return false
}

// uncountedLimit is how many rows are read to count a statement that
// cannot be counted inside a query of ours (a PRAGMA). Past it the
// answer says "more than".
const uncountedLimit = 1000000

// selectRows runs a statement that returns rows: the exact count first,
// then the first keep rows. keep 0 counts only. The count is run first so
// that a runaway query is stopped by the time limit before any row is
// read, and reading the first rows is then never slower than counting.
func selectRows(ctx context.Context, g *guarded, st statement, keep int) (selected, result) {
	sel := selected{st: st}
	wrap := countable(st)
	reads := map[string]bool{}
	if wrap {
		n, r := g.count(ctx, "SELECT count(*) FROM (\n"+st.exec()+"\n)")
		if r.err != nil || r.denial != nil {
			return sel, r
		}
		sel.total = n
		if keep == fitAll {
			keep = maxRows
			if n > maxRows {
				keep = defaultRows
			}
		}
		for _, t := range r.eff.Reads() {
			reads[t] = true
		}
		if keep == 0 {
			sel.reads = keys(reads)
			return sel, r
		}
	}
	if keep == fitAll {
		keep = maxRows
	}
	upTo := keep
	if !wrap {
		upTo = uncountedLimit
	}
	r := g.scan(ctx, st.exec(), keep, upTo)
	if r.err != nil || r.denial != nil {
		return sel, r
	}
	for _, t := range r.eff.Reads() {
		reads[t] = true
	}
	sel.cols, sel.types, sel.rows, sel.reads = r.cols, r.types, r.rows, keys(reads)
	if !wrap {
		sel.total, sel.atLeast = int64(r.read), r.more
	}
	return sel, r
}

// firstLine is the honest summary a result answer starts with. When rows
// are left out it ends with the call that reads the next ones, so a bot
// that reads only the first line still knows the result is not whole.
func (s selected) firstLine() string {
	shown := int64(len(s.rows))
	var line string
	switch {
	case s.atLeast:
		line = count(shown) + " of more than " + count(s.total) + " rows"
	case s.total == 0:
		line = "no rows"
	case shown == s.total && s.total == 1:
		line = "1 row"
	case shown == s.total:
		line = "all " + count(s.total) + " rows"
	default:
		line = count(shown) + " of " + count(s.total) + " rows"
	}
	if len(s.reads) > 0 {
		line += " · from " + strings.Join(s.reads, ", ")
	}
	if shown < s.total || s.atLeast {
		line += " · " + s.restLine()
	}
	return line
}

// restLine says how to read the rows after the ones shown.
func (s selected) restLine() string {
	page := s.pageSize()
	what := "the rest"
	if s.atLeast || s.total-int64(len(s.rows)) > int64(page) {
		what = "the next " + count(int64(page))
	}
	if c, ok := s.restCall(); ok {
		return what + " with " + c.String()
	}
	return what + " with LIMIT " + itoa(page) + " OFFSET " + itoa(len(s.rows)) + " on the select"
}

func (s selected) pageSize() int {
	if s.page > 0 && !s.fit {
		return s.page
	}
	return max(len(s.rows), 1)
}

// restCall is the select of the rows after the ones shown; ok is false
// when the statement cannot be repeated inside a call.
func (s selected) restCall() (answer.Call, bool) {
	q, ok := oneLineSQL(s.st)
	if !ok || len(q) > maxEmbedded || !countable(s.st) {
		return answer.Call{}, false
	}
	if hasWord(s.st, "LIMIT") {
		return sqlCall(fmt.Sprintf("SELECT * FROM (%s) LIMIT %d OFFSET %d", q, s.pageSize(), len(s.rows))), true
	}
	return sqlCall(fmt.Sprintf("%s LIMIT %d OFFSET %d", q, s.pageSize(), len(s.rows))), true
}

// columnsLine lists the result's columns with their declared types.
func (s selected) columnsLine() string {
	if len(s.cols) == 0 {
		return ""
	}
	parts := make([]string, 0, len(s.cols))
	for i, c := range s.cols {
		if i == 30 {
			parts = append(parts, "and "+plural(len(s.cols)-30, "more"))
			break
		}
		p := c
		if i < len(s.types) && s.types[i] != "" {
			p += " " + s.types[i]
		}
		parts = append(parts, p)
	}
	return "columns: " + strings.Join(parts, ", ")
}

// oneLineSQL is the statement on one line, comments dropped, for a next:
// call. ok is false when that cannot be done faithfully: a string or name
// holding a line break.
func oneLineSQL(st statement) (string, bool) {
	var b strings.Builder
	end := 0
	for i, t := range st.toks {
		if strings.ContainsAny(t.text, "\n\r") {
			return "", false
		}
		if i > 0 && t.start > end {
			b.WriteByte(' ')
		}
		b.WriteString(t.text)
		end = t.start + len(t.text)
	}
	return b.String(), true
}
