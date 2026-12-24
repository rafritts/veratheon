package record

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/rafritts/veratheon/internal/mcp/answer"
	"github.com/rafritts/veratheon/internal/mcp/verb"
	"github.com/rafritts/veratheon/internal/obs"
	"github.com/rafritts/veratheon/internal/store"
	"github.com/rafritts/veratheon/internal/workspace"
)

// Page sizes of history: changes to rows, changes of shape, one row's
// changes. Every page says how many there are in all.
const (
	historyPage = 10
	shapePage   = 5
	rowPage     = 10
)

var historyOp = verb.Op{
	Name: "history",
	Summary: "A table's history, newest first, a page at a time: changes of shape with the shape before and after, and changes to rows " +
		"(change id, when, who, the statement's shape, rows changed). row= gives one row's changes with its values before and after.",
	Args: []verb.Arg{
		{Name: "table", Type: verb.String, Required: true, Summary: "The table."},
		{Name: "row", Type: verb.String, Summary: "One row: its key (42), or col=value pairs for a key of several columns."},
		{Name: "since", Type: verb.String, Summary: "Only changes after this time, or after your change with this request_id."},
		{Name: "by", Type: verb.String, Summary: "Only changes by this caller: @name."},
		{Name: "page", Type: verb.Integer, Summary: "Which page, from 1."},
	},
	Build: buildHistory,
}

type historyArgs struct {
	table, row, since, by string
	page                  int
}

func buildHistory(args verb.Args) (verb.Work, error) {
	var h historyArgs
	var err error
	if h.table, err = args.Need("table"); err != nil {
		return verb.Work{}, err
	}
	for _, a := range []struct {
		name string
		to   *string
	}{{"row", &h.row}, {"since", &h.since}, {"by", &h.by}} {
		if *a.to, err = args.String(a.name); err != nil {
			return verb.Work{}, err
		}
		*a.to = strings.TrimSpace(*a.to)
	}
	if h.page, err = args.Int("page", 1); err != nil {
		return verb.Work{}, err
	}
	if h.page < 1 {
		return verb.Work{}, obs.E(obs.BadRequest, "argument page must be 1 or more", nil)
	}
	return verb.Work{Target: h.table, Run: func(ctx context.Context, tx *workspace.Tx) (answer.Answer, error) {
		return runHistory(ctx, tx, h)
	}}, nil
}

func runHistory(ctx context.Context, tx *workspace.Tx, h historyArgs) (answer.Answer, error) {
	s, err := newSession(ctx, tx)
	if err != nil {
		return answer.Answer{}, err
	}
	exists, err := store.TableExists(ctx, tx.Conn, h.table)
	if err != nil {
		return answer.Answer{}, err
	}
	// A dropped table's history stays readable so it can be recovered;
	// a table that never existed is refused as not found.
	if !exists {
		_, nShapes, err := store.TableShapeChanges(ctx, tx.Conn, h.table, store.HistoryFilter{}, 0, 1)
		if err != nil {
			return answer.Answer{}, err
		}
		_, nChanges, err := store.TableChanges(ctx, tx.Conn, h.table, store.HistoryFilter{}, 0, 1)
		if err != nil {
			return answer.Answer{}, err
		}
		if nShapes == 0 && nChanges == 0 {
			if r, err := s.table(ctx, h.table); err != nil || r != nil {
				return answer.Answer{Refusal: r}, err
			}
		}
	}
	f, ref, err := s.historyFilter(ctx, h)
	if err != nil || ref != nil {
		return answer.Answer{Refusal: ref}, err
	}
	if h.row != "" {
		return s.rowHistory(ctx, h, f)
	}
	return s.tableHistory(ctx, h, f, exists)
}

func (s *session) historyFilter(ctx context.Context, h historyArgs) (store.HistoryFilter, *answer.Refusal, error) {
	var f store.HistoryFilter
	if h.since != "" {
		at, ok, err := sinceTime(ctx, s.tx, h.since)
		if err != nil {
			return f, nil, err
		}
		if !ok {
			return f, &answer.Refusal{Code: obs.BadRequest,
				Why: "since must be a time such as 2026-11-26T09:00:00Z, or the request_id of a change you made; this is neither."}, nil
		}
		f.Since = at
	}
	if h.by != "" {
		p, err := store.PrincipalByName(ctx, s.tx.Conn, strings.TrimPrefix(h.by, "@"))
		if obs.CodeOf(err) == obs.NotFound {
			return f, &answer.Refusal{Code: obs.NotFound, Why: "There is no caller named " + h.by + "."}, nil
		}
		if err != nil {
			return f, nil, err
		}
		f.By = p.ID
	}
	return f, nil, nil
}

func (s *session) tableHistory(ctx context.Context, h historyArgs, f store.HistoryFilter, exists bool) (answer.Answer, error) {
	conn := s.tx.Conn
	shapes, nShapes, err := store.TableShapeChanges(ctx, conn, h.table, f, (h.page-1)*shapePage, shapePage)
	if err != nil {
		return answer.Answer{}, err
	}
	changes, nChanges, err := store.TableChanges(ctx, conn, h.table, f, (h.page-1)*historyPage, historyPage)
	if err != nil {
		return answer.Answer{}, err
	}
	on, err := store.TableHistoryOn(ctx, conn, h.table)
	if err != nil {
		return answer.Answer{}, err
	}
	var b strings.Builder
	state := "row history on (kept 90 days)"
	if !on {
		state = "row history off: changes to its rows are not recorded"
	}
	if !exists {
		state = "the table no longer exists"
	}
	fmt.Fprintf(&b, "history of %s%s · %s · %s · %s", h.table, filterText(ctx, s, f), state,
		plural(nShapes, "change")+" of shape", plural(nChanges, "change")+" to rows")
	cut := false
	if len(shapes) > 0 {
		fmt.Fprintf(&b, "\nchanges of shape, newest first (%s):", span(h.page, shapePage, len(shapes), nShapes))
		for _, c := range shapes {
			fmt.Fprintf(&b, "\n  %s · %s · %s%s", when(c.At), s.name(ctx, c.PrincipalID), shapeKindText(c), changeRef(c.ChangeID))
			if c.Before != "" {
				t, c1 := shorten(oneLine(c.Before), 160)
				fmt.Fprintf(&b, "\n      before: %s", t)
				cut = cut || c1
			}
			if c.After != "" {
				t, c1 := shorten(oneLine(c.After), 160)
				fmt.Fprintf(&b, "\n      after:  %s", t)
				cut = cut || c1
			}
		}
	}
	if len(changes) > 0 {
		fmt.Fprintf(&b, "\nchanges to rows, newest first (%s):", span(h.page, historyPage, len(changes), nChanges))
		for _, c := range changes {
			fmt.Fprintf(&b, "\n  %s · %s · %s · %s · %s", changeName(c.ID), when(c.At), s.name(ctx, c.PrincipalID),
				statementShape(c.Change), countsText(c.Inserted, c.Updated, c.Deleted))
			if c.Why != "" {
				t, _ := shorten(oneLine(c.Why), 160)
				fmt.Fprintf(&b, " · why: %q", t)
			}
		}
	}
	if cut {
		fmt.Fprintf(&b, "\nlong shapes are cut (…); record op=describe table=%s shows the shape as it is now.", h.table)
	}
	s.tx.Count(obs.Counts{RowsReturned: int64(len(shapes) + len(changes))})
	a := answer.Answer{Body: b.String()}
	if (h.page*historyPage < nChanges) || (h.page*shapePage < nShapes) {
		a.Next = append(a.Next, historyCall(h, "page", fmt.Sprint(h.page+1)))
	}
	if len(changes) > 0 && exists {
		a.Next = append(a.Next, answer.C("record", "undo", "change", changeName(changes[0].ID), "dry_run", "true"))
	}
	if !exists {
		a.Next = append(a.Next, answer.C("library", "recover", "table", h.table, "at", "<a time before it was dropped>"))
	}
	if exists {
		a.Next = append(a.Next, answer.C("record", "describe", "table", h.table))
	}
	return a, nil
}

func historyCall(h historyArgs, extra ...string) answer.Call {
	args := []string{"table", h.table}
	for _, kv := range [][2]string{{"row", h.row}, {"since", h.since}, {"by", h.by}} {
		if kv[1] != "" {
			args = append(args, kv[0], kv[1])
		}
	}
	return answer.C("record", "history", append(args, extra...)...)
}

func filterText(ctx context.Context, s *session, f store.HistoryFilter) string {
	var parts []string
	if !f.Since.IsZero() {
		parts = append(parts, "since "+when(f.Since))
	}
	if f.By != "" {
		parts = append(parts, "by "+s.name(ctx, f.By))
	}
	if len(parts) == 0 {
		return ""
	}
	return " (" + strings.Join(parts, ", ") + ")"
}

// span is "1–10 of 14", or "all 3".
func span(page, size, shown, total int) string {
	from := (page-1)*size + 1
	if shown == total && page == 1 {
		return "all " + count(int64(total))
	}
	if shown == 0 {
		return fmt.Sprintf("none on page %d of %s", page, count(int64(total)))
	}
	return fmt.Sprintf("%s–%s of %s", count(int64(from)), count(int64(from+shown-1)), count(int64(total)))
}

func when(t time.Time) string { return t.UTC().Format("2006-01-02 15:04:05") }

func changeRef(id int64) string {
	if id == 0 {
		return ""
	}
	return " · " + changeName(id)
}

func shapeKindText(c store.SchemaChange) string {
	s := strings.ReplaceAll(c.Kind, "_", " ")
	if c.RenamedTo != "" {
		s += " " + c.Table + " to " + c.RenamedTo
	}
	if c.MarkedCopy {
		s += " (marked copy kept before it)"
	}
	return s
}

func countsText(ins, upd, del int) string {
	return tableChanges{inserted: ins, updated: upd, deleted: del}.counts()
}

// statementShape is a change's statement with its literals taken out, so
// history shows what kind of change it was without repeating values; a
// load, an undo, a file and a recovery say what they were.
func statementShape(c store.Change) string {
	switch c.Kind {
	case store.ChangeUndo:
		return "undo of " + changeName(c.Undoes)
	case store.ChangeLoad, store.ChangeFile, store.ChangeRecover:
		t, _ := shorten(oneLine(c.Statement), 90)
		return t
	}
	if c.Statement == "" {
		return "(statement not kept)"
	}
	stmts := split(c.Statement)
	if len(stmts) == 0 {
		return "(statement not kept)"
	}
	var b strings.Builder
	for i, st := range stmts {
		if i > 0 {
			b.WriteString("; ")
		}
		b.WriteString(literalsOut(st))
	}
	t, _ := shorten(b.String(), 90)
	return t
}

// literalsOut rebuilds the statement from its tokens, so comments go too,
// with a space wherever the bot left a gap.
func literalsOut(st statement) string {
	var b strings.Builder
	end := 0
	for i, t := range st.toks {
		if i > 0 && t.start > end {
			b.WriteByte(' ')
		}
		if t.kind == tkString || t.kind == tkNumber {
			b.WriteByte('?')
		} else {
			b.WriteString(t.text)
		}
		end = t.start + len(t.text)
	}
	return b.String()
}
