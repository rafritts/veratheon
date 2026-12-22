package record

import (
	"context"
	"sort"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/grants"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/store"
)

// changeAnswer is the status block of a kept change.
func (s *session) changeAnswer(ctx context.Context, p plan, ex *execution, where string) (answer.Answer, error) {
	if len(ex.writes) == 0 && len(ex.shapes) == 0 {
		if p.file != "" {
			return answer.Answer{Body: "ran " + plural(len(ex.ran), "statement") + " from file " + p.file + ": they only read, so nothing changed."}, nil
		}
		return s.readOnWritePath(ctx, p, ex)
	}
	tables, err := byTable(ctx, s.tx.Conn, ex.changes, 1)
	if err != nil {
		return answer.Answer{}, err
	}
	touched := touchedTables(ex, tables)
	st := &answer.Status{Did: did(p, ex), Where: where}
	st.Changed = changedLine(ex, tables)
	st.Checked.Add("Rules", ex.rules.finding(true))
	if ex.drops() {
		st.Checked.Add("marked copy", "kept just before this change")
	} else {
		st.Checked.Add("marked copy", "not needed, nothing was dropped")
	}
	checkedShape := map[string]bool{}
	for _, sh := range ex.shapes {
		line, err := s.shapeChecked(ctx, sh, checkedShape)
		if err != nil {
			return answer.Answer{}, err
		}
		if line != "" {
			st.Checked = append(st.Checked, line)
		}
	}
	if st.Recent, err = s.recent(ctx, touched); err != nil {
		return answer.Answer{}, err
	}
	out, err := changeOutcome("changed", ex, tables, nil, "", s.undoLine(ex, st))
	if err != nil {
		return answer.Answer{}, err
	}
	a := answer.Answer{Status: st, Next: s.changeNext(ctx, ex, touched)}
	if len(ex.last.rows) > 0 {
		text, notes, shown := renderRows(ex.last.cols, ex.last.rows, MaxAnswerBytes/2, rowsView{})
		a.Body = "returned " + plural(shown, "row") + ":\n" + text
		if len(notes) > 0 {
			a.Body += "\n\n" + strings.Join(notes, "\n")
		}
		if out.Rows, err = resultRows(ex.last.rows[:shown]); err != nil {
			return answer.Answer{}, err
		}
	}
	if d := ex.rules.declaredLine(); d != "" {
		a.Body = strings.TrimSpace(d + "\n\n" + a.Body)
	}
	return a.WithData(out)
}

// readOnWritePath answers a call that took the write path but only read.
func (s *session) readOnWritePath(ctx context.Context, p plan, ex *execution) (answer.Answer, error) {
	sel := selected{st: p.stmts[len(p.stmts)-1], cols: ex.last.cols, types: ex.last.types, rows: ex.last.rows,
		total: int64(ex.last.read), atLeast: ex.last.more, reads: keys(ex.reads), page: p.rows, fit: p.fit}
	if p.fit && (sel.total > maxRows || sel.atLeast) && len(sel.rows) > defaultRows {
		sel.rows = sel.rows[:defaultRows]
	}
	// renderSelect cuts sel.rows to those the body shows, so the Data of
	// this answer, kept for replay as every answer of the write path is,
	// holds no more rows than its body.
	body := renderSelect(&sel)
	a := answer.Answer{Body: body, Next: s.selectNext(sel)}
	out, err := readOutcome(sel)
	if err != nil {
		return answer.Answer{}, err
	}
	if len(sel.reads) > 0 {
		if a.Where, err = s.whereAll(ctx, sel.reads); err != nil {
			return answer.Answer{}, err
		}
	}
	return a.WithData(out)
}

// touchedTables are the tables changed, in rows or in shape, in order.
func touchedTables(ex *execution, tables []tableChanges) []string {
	seen := map[string]bool{}
	var out []string
	add := func(t string) {
		if t != "" && !seen[t] {
			seen[t] = true
			out = append(out, t)
		}
	}
	for _, t := range ex.changes.Tables() {
		add(t)
	}
	for _, t := range tables {
		add(t.table)
	}
	for _, sh := range ex.shapes {
		add(sh.table)
		add(sh.renamedTo)
	}
	w := keys(ex.writes)
	sort.Strings(w)
	for _, t := range w {
		add(t)
	}
	return out
}

// did is the first line: the statement, short, on one line.
func did(p plan, ex *execution) string {
	if p.file != "" {
		return "record sql  file " + p.file + ": " + plural(len(ex.ran), "statement") + ", applied as one"
	}
	if len(p.stmts) > 1 {
		return "record sql  " + plural(len(p.stmts), "statement") + ", applied as one"
	}
	q, ok := oneLineSQL(p.stmts[0])
	if !ok {
		q = p.stmts[0].toks[0].upper() + " …"
	}
	q, _ = shorten(q, 90)
	return "record sql  " + q
}

// changedLine is rows changed per table with one example each, and the
// changes of shape.
func changedLine(ex *execution, tables []tableChanges) string {
	var parts []string
	for _, t := range tables {
		part := t.table + ": " + t.counts()
		if len(t.examples) > 0 {
			part += " (e.g. " + t.examples[0].example() + ")"
		}
		parts = append(parts, part)
	}
	for _, sh := range ex.shapes {
		parts = append(parts, shapeLine(sh))
	}
	if len(parts) == 0 {
		return "0 rows changed: the WHERE matched nothing. If you expected rows, someone may have changed them first."
	}
	return strings.Join(parts, " · ")
}

// shapeChecked is the checked: entry after a change of shape: who else
// reads the table, once per table however many statements changed it. The
// shape itself is on the changed: line, except after a rename, which says
// only the names. An index changes nobody's reading and says nothing here.
func (s *session) shapeChecked(ctx context.Context, sh shapeChange, done map[string]bool) (string, error) {
	name := sh.table
	if sh.renamedTo != "" {
		name = sh.renamedTo
	}
	if done[name] || indexLine(sh) != "" {
		return "", nil
	}
	done[name] = true
	if sh.after == nil {
		return name + ": gone", nil
	}
	readers, err := s.readersOf(ctx, name)
	if err != nil {
		return "", err
	}
	if sh.kind == "rename_table" {
		return "shape of " + name + ": (" + sh.after.columnsText() + "); " + readers, nil
	}
	return "who else reads " + name + ": " + readers, nil
}

// changeNext offers what makes sense after a change. Reading the rows back
// is never among them: the status block already said what changed.
func (s *session) changeNext(ctx context.Context, ex *execution, tables []string) []answer.Call {
	var out []answer.Call
	for _, sh := range ex.shapes {
		t := sh.table
		if sh.renamedTo != "" {
			t = sh.renamedTo
		}
		if sh.after != nil && s.may(grants.Read, t) {
			out = append(out, answer.C("record", "describe", "table", t))
			if sh.kind == "create_table" && s.may(grants.Manage, t) {
				out = append(out, answer.C("record", "describe", "table", t, "description", "…"))
			}
		}
	}
	for _, t := range tables {
		if ok, err := store.TableExists(ctx, s.tx.Conn, t); err == nil && ok && s.may(grants.Read, t) {
			out = append(out, answer.C("record", "status", "table", t, "since", store.FormatTime(s.tx.Now)))
		}
	}
	if len(out) == 0 {
		out = append(out, answer.C("record", "tables"))
	}
	out = distinctCalls(out)
	if len(out) > answer.MaxNext {
		out = out[:answer.MaxNext]
	}
	return out
}

// distinctCalls drops a call offered twice, as when two statements of one
// call changed the same table.
func distinctCalls(calls []answer.Call) []answer.Call {
	seen := map[string]bool{}
	out := calls[:0]
	for _, c := range calls {
		if k := c.String(); !seen[k] {
			seen[k] = true
			out = append(out, c)
		}
	}
	return out
}
