package search

import "strings"

// Expr is the FTS5 expression that matches a term: the word and the
// inflections of it the index holds (Forms), a phrase, or a start of a word
// the bot wrote with *; and each synonym as written. Only folded letters
// and digits ever go inside the quotes, so the expression cannot carry
// FTS5 syntax.
func (t Term) Expr() string {
	var parts []string
	switch {
	case t.Date && t.Prefix:
		parts = t.datePhrases()
	case t.Prefix:
		parts = append(parts, `"`+strings.Join(t.Words, " ")+`"*`)
	case t.Phrase() || t.Exact || len(t.Forms) == 0:
		parts = append(parts, `"`+strings.Join(t.Words, " ")+`"`)
	default:
		for _, f := range t.Forms {
			parts = append(parts, `"`+f+`"`)
		}
	}
	for _, f := range t.Also {
		parts = append(parts, `"`+strings.Join(f, " ")+`"`)
	}
	if len(parts) == 1 {
		return parts[0]
	}
	return "(" + strings.Join(parts, " OR ") + ")"
}

// ExactExpr is the expression for the word as written alone, without its
// other forms or synonyms: what ranks an exact match above an inflection.
func (t Term) ExactExpr() string {
	if t.Date && t.Prefix {
		return Or(t.datePhrases())
	}
	if t.Prefix {
		return `"` + strings.Join(t.Words, " ") + `"*`
	}
	return `"` + strings.Join(t.Words, " ") + `"`
}

// datePhrases is a date written with a trailing * as the phrases it
// stands for. A month or day is at most two digits, so 2026-03-1* is
// 2026 03 1 and 2026 03 10 to 19, not every number beginning with 1: as an
// FTS5 prefix the last piece would merge the doclist of every token
// starting with it, which on a large workspace took seconds.
func (t Term) datePhrases() []string {
	n := len(t.Words)
	last := t.Words[n-1]
	head := strings.Join(t.Words[:n-1], " ") + " "
	out := []string{`"` + head + last + `"`}
	if len(last) == 1 {
		for d := '0'; d <= '9'; d++ {
			out = append(out, `"`+head+last+string(d)+`"`)
		}
	}
	return out
}

// Matches says whether a folded word is one of the term's single-word
// forms: what Expr matches, read in Go, for marking a passage.
func (t Term) Matches(word string) bool {
	if t.Prefix {
		return len(t.Words) == 1 && strings.HasPrefix(word, t.Words[0])
	}
	if len(t.Words) == 1 {
		if word == t.Words[0] || (!t.Exact && SameWord(word, t.Words[0])) {
			return true
		}
	}
	for _, f := range t.Also {
		if len(f) == 1 && word == f[0] {
			return true
		}
	}
	return false
}

// Or joins expressions so any matches.
func Or(exprs []string) string {
	switch len(exprs) {
	case 0:
		return ""
	case 1:
		return exprs[0]
	}
	return "(" + strings.Join(exprs, " OR ") + ")"
}

// And joins expressions so all must match.
func And(exprs []string) string {
	switch len(exprs) {
	case 0:
		return ""
	case 1:
		return exprs[0]
	}
	return "(" + strings.Join(exprs, " AND ") + ")"
}

// In limits an expression to columns of the index, by name.
func In(columns []string, expr string) string {
	if len(columns) == 0 {
		return expr
	}
	return "{" + strings.Join(columns, " ") + "} : (" + expr + ")"
}
