package record

import (
	"strconv"
	"strings"
	"unicode/utf8"
)

// A result of few rows is shown one value per line, each in full up to
// fullValueRunes, so a bot can read a long value without slicing it. A
// value longer than the cap is read in pieces with substr, and a substr's
// result is itself a value of a small result, so that hint works when
// followed.
const (
	fullRowsMax    = 5
	fullValueRunes = 4000
)

type fullOut struct {
	text      string
	rowsShown int
	cut       []string // columns whose value passed the cap, in order, once each
	limit     int      // the cap the values were held to
}

// full renders rows one value per line within budget bytes. The cap per
// value is fullValueRunes, lowered until the whole result fits; a result
// that cannot fit even with values of a grid's width reports ok false.
func full(cols []string, rows [][]any, budget int) (fullOut, bool) {
	for limit := fullValueRunes; limit >= cellRunes; limit /= 2 {
		if f := fullAt(cols, rows, limit); len(f.text) <= budget {
			return f, true
		}
	}
	return fullOut{}, false
}

func fullAt(cols []string, rows [][]any, limit int) fullOut {
	f := fullOut{limit: limit}
	seen := map[string]bool{}
	var b strings.Builder
	for r, row := range rows {
		if len(rows) > 1 {
			if r > 0 {
				b.WriteByte('\n')
			}
			b.WriteString("row " + itoa(r+1) + "\n")
		}
		for c, name := range cols {
			var v any
			if c < len(row) {
				v = row[c]
			}
			s, cut := fullValue(v, limit)
			if cut && !seen[name] {
				seen[name] = true
				f.cut = append(f.cut, name)
			}
			b.WriteString("  " + name + ":")
			if strings.ContainsAny(s, "\n\r") {
				lines := strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n")
				b.WriteString(" (" + plural(len(lines), "line") + ", each indented 4 spaces here)\n")
				for _, l := range lines {
					b.WriteString("    " + l + "\n")
				}
				continue
			}
			b.WriteString(" " + s + "\n")
		}
		f.rowsShown++
	}
	f.text = strings.TrimRight(b.String(), "\n")
	return f
}

// fullValue is a value as the full view shows it: strings as they are, up
// to limit runes, and the rest as a grid cell shows them.
func fullValue(v any, limit int) (string, bool) {
	s, ok := v.(string)
	if !ok {
		return cell(v, limit)
	}
	if utf8.RuneCountInString(s) <= limit {
		return s, false
	}
	return string([]rune(s)[:limit]) + "…", true
}

// note says which values passed the cap and how to read the rest, naming
// a column so the call can be sent as it reads.
func (f fullOut) note() string {
	if len(f.cut) == 0 {
		return ""
	}
	c := f.cut[0]
	return "values of " + strings.Join(f.cut, ", ") + " cut at " + count(int64(f.limit)) + " characters: read the rest in pieces, " +
		"select substr(" + c + ", " + strconv.Itoa(f.limit+1) + ", " + strconv.Itoa(f.limit) + ") with the same from and where, then from " + strconv.Itoa(2*f.limit+1) + " and so on"
}
