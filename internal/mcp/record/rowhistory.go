package record

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/sqlquote"
	"github.com/rafritts/veratheon-tyrant/internal/store"
)

// rowKey is a row named in a call: the key columns and the forms the
// values may have been stored in.
type rowKey struct {
	names []string
	forms [][]any // per column, the candidate values: 42 and "42"
}

// keys is every stored form of the key, as row history keeps keys.
func (k rowKey) keys() []string {
	out := []string{""}
	var rows [][]any = [][]any{nil}
	for _, f := range k.forms {
		var next [][]any
		for _, r := range rows {
			for _, v := range f {
				next = append(next, append(append([]any{}, r...), v))
			}
		}
		rows = next
	}
	out = out[:0]
	for _, r := range rows {
		out = append(out, jsonObject(k.names, r))
	}
	return out
}

// label is the row as a bot reads it.
func (k rowKey) label() string {
	parts := make([]string, len(k.names))
	for i, n := range k.names {
		parts[i] = n + "=" + literal(k.forms[i][0], 24)
	}
	return strings.Join(parts, " ")
}

// parseRowKey reads row= for a table: 42 for a table keyed by one column
// or by rowid, or col=value pairs for a key of several columns. The table
// may be gone, in which case its key is read from history.
func (s *session) parseRowKey(ctx context.Context, table, row string) (rowKey, *answer.Refusal, error) {
	keyCols, err := s.keyColumns(ctx, table)
	if err != nil {
		return rowKey{}, nil, err
	}
	k := rowKey{}
	if !strings.Contains(row, "=") {
		if len(keyCols) > 1 {
			return k, keyRefusal(table, keyCols), nil
		}
		k.names = keyCols
		k.forms = [][]any{forms(row)}
		return k, nil, nil
	}
	given := map[string]string{}
	for _, part := range strings.FieldsFunc(row, func(r rune) bool { return r == ',' || r == ' ' }) {
		name, val, ok := strings.Cut(part, "=")
		if !ok {
			return k, keyRefusal(table, keyCols), nil
		}
		given[strings.TrimSpace(name)] = strings.Trim(strings.TrimSpace(val), `'"`)
	}
	for _, c := range keyCols {
		v, ok := given[c]
		if !ok || len(given) != len(keyCols) {
			return k, keyRefusal(table, keyCols), nil
		}
		k.names = append(k.names, c)
		k.forms = append(k.forms, forms(v))
	}
	return k, nil, nil
}

func keyRefusal(table string, cols []string) *answer.Refusal {
	ex := make([]string, len(cols))
	for i, c := range cols {
		ex[i] = c + "=…"
	}
	return &answer.Refusal{Code: obs.BadRequest, Why: "Rows of " + table + " are named by " + strings.Join(cols, ", ") +
		": write row=" + strings.Join(ex, ",") + "."}
}

// forms are the values a key typed as text may have been stored as.
func forms(v string) []any {
	v = strings.Trim(strings.TrimSpace(v), `'"`)
	out := []any{}
	if i, err := strconv.ParseInt(v, 10, 64); err == nil {
		out = append(out, i)
	} else if f, err := strconv.ParseFloat(v, 64); err == nil {
		out = append(out, f)
	}
	return append(out, v)
}

// keyColumns are the columns that name a row of the table, in key order:
// its primary key, or rowid. For a table that is gone, the key recorded
// in its history.
func (s *session) keyColumns(ctx context.Context, table string) ([]string, error) {
	cols, err := readColumns(ctx, s.tx.Conn, table)
	if err != nil {
		return nil, err
	}
	if len(cols) == 0 {
		recent, err := store.RowChangesSince(ctx, s.tx.Conn, table, s.tx.Now.AddDate(-10, 0, 0), 1)
		if err != nil || len(recent) == 0 {
			return []string{"rowid"}, err
		}
		k, err := decodeRow(recent[0].Key)
		if err != nil || k == nil {
			return []string{"rowid"}, err
		}
		return k.names, nil
	}
	key := make([]string, 0, 2)
	for pos := 1; ; pos++ {
		found := false
		for _, c := range cols {
			if c.pk == pos {
				key, found = append(key, c.name), true
			}
		}
		if !found {
			break
		}
	}
	if len(key) == 0 {
		return []string{"rowid"}, nil
	}
	return key, nil
}

// newKeyExpr is SQL that reads the key of an update's new values, so a
// row is followed across a change of its key.
func newKeyExpr(names []string) string {
	if len(names) == 1 && names[0] == "rowid" {
		return ""
	}
	parts := make([]string, 0, 2*len(names))
	for _, n := range names {
		lit := sqlquote.String(n)
		path := sqlquote.String(`$."` + strings.ReplaceAll(n, `"`, `\"`) + `"`)
		parts = append(parts, lit, "json_extract(new_values, "+path+")")
	}
	return "json_object(" + strings.Join(parts, ", ") + ")"
}

func (s *session) rowHistory(ctx context.Context, h historyArgs, f store.HistoryFilter) (answer.Answer, error) {
	k, ref, err := s.parseRowKey(ctx, h.table, h.row)
	if err != nil || ref != nil {
		return answer.Answer{Refusal: ref}, err
	}
	list, total, err := store.RowKeyHistory(ctx, s.tx.Conn, h.table, k.keys(), newKeyExpr(k.names), f, (h.page-1)*rowPage, rowPage)
	if err != nil {
		return answer.Answer{}, err
	}
	var b strings.Builder
	fmt.Fprintf(&b, "history of %s row %s%s · %s", h.table, k.label(), filterText(ctx, s, f), plural(total, "change"))
	if total == 0 {
		on, err := store.TableHistoryOn(ctx, s.tx.Conn, h.table)
		if err != nil {
			return answer.Answer{}, err
		}
		if !on {
			b.WriteString(": row history is off for this table")
		} else {
			b.WriteString(" recorded in the last 90 days")
		}
	} else {
		fmt.Fprintf(&b, ", newest first (%s):", span(h.page, rowPage, len(list), total))
	}
	cut := false
	for _, c := range list {
		line, c1, err := rowChangeLine(c)
		if err != nil {
			return answer.Answer{}, err
		}
		cut = cut || c1
		fmt.Fprintf(&b, "\n  %s · %s · %s · %s", when(c.At), s.name(ctx, c.PrincipalID), changeName(c.ChangeID), line)
		if c.Why != "" {
			t, _ := shorten(oneLine(c.Why), 160)
			fmt.Fprintf(&b, " · why: %q", t)
		}
	}
	if cut {
		b.WriteString("\nlong values are cut (…); record op=sql shows the row as it is now.")
	}
	s.tx.Count(obs.Counts{RowsReturned: int64(len(list))})
	a := answer.Answer{Body: b.String()}
	if h.page*rowPage < total {
		a.Next = append(a.Next, historyCall(h, "page", fmt.Sprint(h.page+1)))
	}
	if len(list) > 0 && list[0].ChangeID > 0 {
		a.Next = append(a.Next, answer.C("record", "undo", "change", changeName(list[0].ChangeID), "dry_run", "true"))
	}
	a.Next = append(a.Next, answer.C("record", "history", "table", h.table))
	return a, nil
}

// rowChangeLine is one change to a row: the values it was given, the
// values it lost, or each changed column before and after.
func rowChangeLine(c store.RowChange) (string, bool, error) {
	old, err := decodeRow(c.Old)
	if err != nil {
		return "", false, err
	}
	nw, err := decodeRow(c.New)
	if err != nil {
		return "", false, err
	}
	cut := false
	val := func(v any) string {
		s := literal(v, 60)
		if strings.HasSuffix(s, "…") {
			cut = true
		}
		return s
	}
	whole := func(r *jsonRow) string {
		parts := make([]string, len(r.names))
		for i, n := range r.names {
			parts[i] = n + "=" + val(r.vals[i])
		}
		return strings.Join(parts, ", ")
	}
	switch c.Op {
	case "insert":
		return "added: " + whole(nw), cut, nil
	case "delete":
		return "removed: " + whole(old), cut, nil
	}
	var diffs []string
	for i, n := range nw.names {
		ov, _ := old.value(n)
		if same(ov, nw.vals[i]) {
			continue
		}
		diffs = append(diffs, n+" "+val(ov)+" → "+val(nw.vals[i]))
	}
	if len(diffs) == 0 {
		return "set to the values it already had", false, nil
	}
	return "updated: " + strings.Join(diffs, ", "), cut, nil
}
