package rules

import (
	"math"
	"strconv"
	"strings"
)

// A table's Rules are checked against the rows one write changes, as they
// stand once every statement of the write has run and before it is kept:
// the caller (record) captures the changed rows and works out which rows
// share values with others, so the checker stays plain code over values.

// Row is one row a write added or changed, as it is after the write.
type Row struct {
	Key    string         // how a bot names it: id=42
	Values map[string]any // by column; int64, float64, string, []byte or nil
}

// TableWrite is what one write did to one table.
type TableWrite struct {
	Table     string
	Columns   []string // the table's columns, to check that a Rule's columns exist
	Rows      []Row    // added or changed, in the order first changed
	Removed   []string // keys of rows the write removed
	Added     int      // rows added less rows removed
	RowsAfter int64
	// Shared reports whether another row holds the same values in cols as
	// row does. Used by unique Rules.
	Shared func(cols []string, row Row) (bool, error)
}

// maxNamed is how many offending rows a broken table Rule names.
const maxNamed = 3

// CheckTable returns, in the order given, each Rule in force on the table
// and whether the write keeps it.
func CheckTable(rs []Rule, w TableWrite) ([]Result, error) {
	var out []Result
	for _, r := range rs {
		if !r.InForce() || r.On.Kind != OnTable || r.On.Name != w.Table || !r.Kind.ForTable() {
			continue
		}
		res, err := checkTable(r, w)
		if err != nil {
			return nil, err
		}
		out = append(out, res)
	}
	return out, nil
}

func checkTable(r Rule, w TableWrite) (Result, error) {
	res := Result{Rule: r, State: Holds}
	p := r.Params
	actual := map[string]string{}
	for _, c := range append(append([]string{}, p.Columns...), p.Column) {
		if c == "" {
			continue
		}
		name, ok := columnName(w.Columns, c)
		if !ok {
			res.State, res.Wrong = Broken, w.Table+" has no column "+c+", which the Rule names."
			res.Fix = Fix{Text: "ask the librarian to correct the Rule (library op=rule action=list on=table:" + w.Table + ")."}
			return res, nil
		}
		actual[c] = name
	}
	var bad []string
	note := func(row Row, why string) {
		bad = append(bad, row.Key+" ("+why+")")
	}
	switch r.Kind {
	case Required:
		for _, row := range w.Rows {
			var empty []string
			for _, c := range p.Columns {
				if blank(rowValue(row, actual[c])) {
					empty = append(empty, c)
				}
			}
			if len(empty) > 0 {
				note(row, strings.Join(empty, ", ")+" empty")
			}
		}
	case OneOf:
		col := actual[p.Column]
		for _, row := range w.Rows {
			v := rowValue(row, col)
			if v != nil && !containsText(p.Values, text(v)) {
				note(row, p.Column+" is "+shown(v))
			}
		}
	case Matches:
		col := actual[p.Column]
		for _, row := range w.Rows {
			v := rowValue(row, col)
			if v != nil && !match(p.Pattern, text(v)) {
				note(row, p.Column+" is "+shown(v))
			}
		}
	case Range:
		col := actual[p.Column]
		for _, row := range w.Rows {
			v := rowValue(row, col)
			if v == nil {
				continue
			}
			n, ok := number(v)
			switch {
			case !ok:
				note(row, p.Column+" is "+shown(v)+", not a number")
			case p.Min != nil && n < *p.Min, p.Max != nil && n > *p.Max:
				note(row, p.Column+" is "+num(n))
			}
		}
	case Unique:
		cols := make([]string, len(p.Columns))
		for i, c := range p.Columns {
			cols[i] = actual[c]
		}
		for _, row := range w.Rows {
			dup, err := w.Shared(cols, row)
			if err != nil {
				return res, err
			}
			if dup {
				note(row, "another row has the same "+strings.Join(p.Columns, ", "))
			}
		}
	case NoDelete:
		for _, k := range w.Removed {
			bad = append(bad, k)
		}
	case MaxRows:
		if w.Added > 0 && w.RowsAfter > int64(p.Rows) {
			res.State = Broken
			res.Wrong = w.Table + " would hold " + itoa(int(w.RowsAfter)) + " rows; the Rule allows at most " + itoa(p.Rows) + "."
			res.Fix = Fix{Text: "remove " + itoa(int(w.RowsAfter)-p.Rows) + " rows first, or add fewer."}
			return res, nil
		}
	}
	if len(bad) == 0 {
		return res, nil
	}
	res.State = Broken
	res.Wrong = rowsWrong(r, bad)
	res.Fix = Fix{Text: tableFix(r)}
	return res, nil
}

func rowsWrong(r Rule, bad []string) string {
	shownRows := bad
	if len(shownRows) > maxNamed {
		shownRows = shownRows[:maxNamed]
	}
	s := strings.Join(shownRows, ", ")
	if more := len(bad) - len(shownRows); more > 0 {
		s += " and " + count(more, "more row")
	}
	if r.Kind == NoDelete {
		return count(len(bad), "row") + " would be removed: " + s + "."
	}
	return count(len(bad), "row") + " would break it: " + s + "."
}

func tableFix(r Rule) string {
	p := r.Params
	switch r.Kind {
	case Required:
		return "give every row a value in " + strings.Join(p.Columns, ", ") + "."
	case OneOf:
		return "set " + p.Column + " to one of " + quoteAll(p.Values) + ", or leave it NULL."
	case Matches:
		return "make " + p.Column + " match " + p.Pattern + ", or leave it NULL."
	case Range:
		return "keep " + p.Column + " " + rangeText(p.Min, p.Max) + "."
	case Unique:
		return "change the rows so no two share " + strings.Join(p.Columns, ", ") + "; look for the existing row first."
	case NoDelete:
		return "do not remove rows here; mark them instead, with a column such as status."
	}
	return "change the rows to satisfy it."
}

func columnName(cols []string, c string) (string, bool) {
	for _, x := range cols {
		if strings.EqualFold(x, c) {
			return x, true
		}
	}
	return "", false
}

func rowValue(row Row, col string) any {
	if v, ok := row.Values[col]; ok {
		return v
	}
	for k, v := range row.Values {
		if strings.EqualFold(k, col) {
			return v
		}
	}
	return nil
}

func blank(v any) bool {
	switch x := v.(type) {
	case nil:
		return true
	case string:
		return strings.TrimSpace(x) == ""
	case []byte:
		return len(x) == 0
	}
	return false
}

// text is a value as a Rule compares it: numbers as SQLite prints them.
func text(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case []byte:
		return string(x)
	case int64:
		return strconv.FormatInt(x, 10)
	case float64:
		return num(x)
	case bool:
		if x {
			return "1"
		}
		return "0"
	}
	return ""
}

func shown(v any) string {
	switch v.(type) {
	case string, []byte:
		return quote(text(v))
	}
	return text(v)
}

func containsText(set []string, s string) bool {
	for _, x := range set {
		if x == s {
			return true
		}
	}
	return false
}

func number(v any) (float64, bool) {
	switch x := v.(type) {
	case int64:
		return float64(x), true
	case float64:
		return x, !math.IsNaN(x) && !math.IsInf(x, 0)
	case string:
		f, err := strconv.ParseFloat(strings.TrimSpace(x), 64)
		return f, err == nil && !math.IsNaN(f) && !math.IsInf(f, 0)
	}
	return 0, false
}

func num(f float64) string { return strconv.FormatFloat(f, 'g', -1, 64) }
