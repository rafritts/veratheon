package record

import "strings"

// named reports, for each result column, whether the statement named it
// in its select list rather than getting it from a *. A column a bot
// named is never left out of an answer for width; one that came only
// from a * may be, and the answer says which. Anything that is not a
// plain SELECT (VALUES, a PRAGMA, RETURNING after a change) names every
// column it returns.
func named(st *statement, cols []string) []bool {
	out := make([]bool, len(cols))
	for i := range out {
		out[i] = true
	}
	if st == nil {
		return out
	}
	list, ok := selectList(st.toks)
	if !ok {
		return out
	}
	star := false
	names := map[string]bool{}
	for i, t := range list {
		switch t.kind {
		case tkPunct:
			if t.text == "*" && t.depth == list[0].depth && (i == 0 || list[i-1].text == "," || list[i-1].text == ".") {
				star = true
			}
		case tkWord, tkQuoted:
			names[strings.ToLower(unquote(t.text))] = true
		}
	}
	if !star {
		return out
	}
	for i, c := range cols {
		out[i] = names[strings.ToLower(c)]
	}
	return out
}

// selectList is the tokens of the first select list at the statement's
// top level: after SELECT (and DISTINCT or ALL), up to FROM. A WITH's own
// selects are inside parentheses, so the first top-level SELECT is the
// main one.
func selectList(toks []token) ([]token, bool) {
	for i, t := range toks {
		if t.depth != 0 || t.upper() != "SELECT" {
			continue
		}
		j := i + 1
		if j < len(toks) && (toks[j].upper() == "DISTINCT" || toks[j].upper() == "ALL") {
			j++
		}
		k := j
		for k < len(toks) && !(toks[k].depth == 0 && toks[k].upper() == "FROM") {
			k++
		}
		if k == j {
			return nil, false
		}
		return toks[j:k], true
	}
	return nil, false
}
