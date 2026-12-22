package record

import (
	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/sqlquote"
)

// maxEmbedded is the longest statement a next: call repeats inside a new
// one. Longer ones are not offered back: the call would be a wall of text.
const maxEmbedded = 400

// exportFrom is the result size from which export is offered: more rows
// than a few pages of an answer.
const exportFrom = 1000

func sqlCall(q string) answer.Call { return answer.C("record", "sql", "sql", q) }

// selectNext offers what makes sense after a result: narrow it by its most
// common value, count it by that column, see the next rows, export the
// whole of a large result, describe the table when one was read.
func (s *session) selectNext(sel selected) []answer.Call {
	var out []answer.Call
	q, ok := oneLineSQL(sel.st)
	shown := int64(len(sel.rows))
	if ok && len(q) <= maxEmbedded && countable(sel.st) && sel.total > shown {
		from := "(" + q + ")"
		if t, simple := plainTable(sel.st); simple {
			from = sqlquote.Name(t)
		}
		if c, v, ok := narrowBy(sel); ok {
			out = append(out,
				sqlCall("SELECT * FROM "+from+" WHERE "+sqlquote.Name(c)+" = "+v),
				sqlCall("SELECT "+sqlquote.Name(c)+", count(*) FROM "+from+" GROUP BY 1 ORDER BY 2 DESC"))
		}
		if c, ok := sel.restCall(); ok {
			out = append(out, c)
		}
		if sel.total > exportFrom {
			out = append(out, answer.C("record", "export", "sql", q))
		}
	}
	// Describing the table follows from reading one table. After a join
	// a describe of each table is not a next step, only tokens, so none is
	// offered.
	if len(sel.reads) == 1 && len(out) < answer.MaxNext {
		out = append(out, answer.C("record", "describe", "table", sel.reads[0]))
	}
	if len(sel.reads) == 0 && len(out) == 0 {
		out = append(out, answer.C("record", "tables"))
	}
	return out
}

// plainTable reports whether the statement is SELECT * FROM <table> and
// nothing more, so a narrower call can name the table directly.
func plainTable(st statement) (string, bool) {
	t := st.toks
	if len(t) != 4 || t[0].upper() != "SELECT" || t[1].text != "*" || t[2].upper() != "FROM" {
		return "", false
	}
	if t[3].kind != tkWord && t[3].kind != tkQuoted {
		return "", false
	}
	return unquote(t[3].text), true
}

// narrowBy picks the column to narrow by: one with few distinct values
// whose most common value can be written as SQL.
func narrowBy(sel selected) (string, string, bool) {
	best := -1
	var lit string
	for i, c := range sel.prof.cols {
		if len(c.top) == 0 || c.distinct > 50 {
			continue
		}
		v, ok := sqlLiteral(c.top[0].v)
		if !ok {
			continue
		}
		if best < 0 || c.distinct < sel.prof.cols[best].distinct {
			best, lit = i, v
		}
	}
	if best < 0 {
		return "", "", false
	}
	return sel.prof.cols[best].name, lit, true
}

func hasWord(st statement, w string) bool {
	for _, t := range st.toks {
		if t.depth == 0 && t.upper() == w {
			return true
		}
	}
	return false
}
