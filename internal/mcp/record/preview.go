package record

import "strings"

// preview says exactly what the call would do: rows that would change per
// table with up to three examples before and after, changes of shape, and
// whether a marked copy would be kept first.
func (s *session) preview(lead string, ex *execution, tables []tableChanges, risky []string) string {
	var b strings.Builder
	line := func(t string) {
		if b.Len() > 0 {
			b.WriteByte('\n')
		}
		b.WriteString(t)
	}
	if lead != "" {
		line(lead)
	}
	if len(risky) > 0 {
		line("it would need confirming: " + joinAnd(risky) + ".")
	}
	if len(tables) == 0 && len(ex.shapes) == 0 {
		line("rows that would change: none")
	}
	for _, t := range tables {
		size := ""
		if before := t.rowsBefore(); before >= 0 {
			size = " (of " + plural(int(before), "row") + ")"
		}
		line(t.table + ": " + t.counts() + size)
		for _, e := range t.examples {
			line("  " + e.example())
		}
		if more := t.total() - len(t.examples); more > 0 {
			line("  … and " + plural(more, "more row"))
		}
	}
	for _, sh := range ex.shapes {
		line(shapeLine(sh))
	}
	if ex.drops() {
		line("marked copy: a copy of the whole workspace would be kept first, so the human can restore it")
	} else {
		line("marked copy: not needed, nothing would be dropped")
	}
	return b.String()
}

// shapeLine says what a change of shape does, with the shape after.
func shapeLine(sh shapeChange) string {
	switch sh.kind {
	case "create_table", "create_view":
		return "creates " + sh.table + " (" + sh.after.columnsText() + ")"
	case "drop_table", "drop_view":
		return "drops " + sh.table + ", which had columns (" + sh.before.columnsText() + ")"
	case "rename_table":
		return "renames " + sh.table + " to " + sh.renamedTo
	}
	if l := indexLine(sh); l != "" {
		return l
	}
	if sh.droppedColumn() {
		return "drops a column of " + sh.table + ": now (" + sh.after.columnsText() + ")"
	}
	what := strings.ReplaceAll(sh.kind, "_", " ")
	return what + " " + sh.table + ": now (" + sh.after.columnsText() + ")"
}

// indexLine says which indexes a change added or dropped, by their own
// statement, "adds index fin_a_v ON fin_a (v)": an index changes no
// column, so the table's shape is not repeated. "" when no index changed.
func indexLine(sh shapeChange) string {
	if sh.before == nil || sh.after == nil {
		return ""
	}
	had := map[string]bool{}
	for _, i := range sh.before.indexes {
		had[i] = true
	}
	has := map[string]bool{}
	var parts []string
	for _, i := range sh.after.indexes {
		has[i] = true
		if !had[i] {
			parts = append(parts, "adds "+indexText(i))
		}
	}
	for _, i := range sh.before.indexes {
		if !has[i] {
			parts = append(parts, "drops "+indexText(i))
		}
	}
	if len(parts) == 0 || sh.before.columnsText() != sh.after.columnsText() {
		return ""
	}
	return strings.Join(parts, " · ")
}

// indexText is an index's statement without its CREATE: "index fin_a_v ON
// fin_a (v)", "unique index …".
func indexText(stmt string) string {
	s := strings.TrimSpace(stmt)
	for _, p := range []string{"CREATE UNIQUE INDEX ", "CREATE INDEX "} {
		if len(s) >= len(p) && strings.EqualFold(s[:len(p)], p) {
			return strings.ToLower(strings.TrimPrefix(p, "CREATE ")) + s[len(p):]
		}
	}
	return s
}
