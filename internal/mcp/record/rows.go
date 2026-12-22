package record

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"strconv"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/sqlquote"
	"github.com/rafritts/veratheon-tyrant/internal/store"
)

// rowChange is one changed row, ready to be recorded and shown.
type rowChange struct {
	stmt     int
	table    string
	op       rowOp
	names    []string
	keyCols  []int // positions of the key columns in names; none means rowid
	rowid    int64
	newRowID int64 // the rowid after an insert or update
	old, new []any
}

// key is the row's key as JSON: the primary key columns, or the rowid.
func (c rowChange) key() string {
	vals := c.new
	if c.op != opInsert {
		vals = c.old
	}
	if len(c.keyCols) == 0 {
		return `{"rowid":` + strconv.FormatInt(c.rowid, 10) + `}`
	}
	names := make([]string, len(c.keyCols))
	kv := make([]any, len(c.keyCols))
	for i, p := range c.keyCols {
		names[i] = c.names[p]
		if p < len(vals) {
			kv[i] = vals[p]
		}
	}
	return jsonObject(names, kv)
}

// keyText is the key as a bot reads it: id=3, or k1="a" k2=1.
func (c rowChange) keyText() string {
	vals := c.new
	if c.op != opInsert {
		vals = c.old
	}
	if len(c.keyCols) == 0 {
		return "rowid=" + strconv.FormatInt(c.rowid, 10)
	}
	parts := make([]string, len(c.keyCols))
	for i, p := range c.keyCols {
		var v any
		if p < len(vals) {
			v = vals[p]
		}
		parts[i] = c.names[p] + "=" + literal(v, 24)
	}
	return strings.Join(parts, " ")
}

// example is the change as one line: what it was and what it is now.
func (c rowChange) example() string {
	switch c.op {
	case opInsert:
		return "added " + rowText(c.names, c.new)
	case opDelete:
		return "removed " + rowText(c.names, c.old)
	}
	var diffs []string
	for i := range c.names {
		if i >= len(c.old) || i >= len(c.new) || same(c.old[i], c.new[i]) {
			continue
		}
		diffs = append(diffs, c.names[i]+" "+literal(c.old[i], 30)+" → "+literal(c.new[i], 30))
	}
	if len(diffs) == 0 {
		return c.keyText() + ": set to the values it already had"
	}
	if len(diffs) > 4 {
		diffs = append(diffs[:4], "and "+plural(len(diffs)-4, "more column"))
	}
	return c.keyText() + ": " + strings.Join(diffs, ", ")
}

func rowText(names []string, vals []any) string {
	parts := make([]string, 0, len(names))
	for i, n := range names {
		if i == 6 {
			parts = append(parts, "…")
			break
		}
		var v any
		if i < len(vals) {
			v = vals[i]
		}
		parts = append(parts, n+"="+literal(v, 30))
	}
	return "(" + strings.Join(parts, ", ") + ")"
}

func same(a, b any) bool {
	switch x := a.(type) {
	case []byte:
		y, ok := b.([]byte)
		return ok && string(x) == string(y)
	}
	return a == b
}

// record is the history row for the change.
func (c rowChange) record(principal, request string, at store.RowChange) store.RowChange {
	r := at
	r.Table, r.Op, r.Key, r.Stmt = c.table, c.op.String(), c.key(), c.stmt+1
	r.PrincipalID, r.RequestID = principal, request
	if c.old != nil {
		r.Old = jsonObject(c.names, c.old)
	}
	if c.new != nil {
		r.New = jsonObject(c.names, c.new)
	}
	return r
}

// tableChanges is what one call did to one table.
type tableChanges struct {
	table                      string
	inserted, updated, deleted int
	examples                   []rowChange // the first few, in the order they happened
	rowsAfter                  int64       // -1 when the table no longer exists
}

func (t tableChanges) total() int { return t.inserted + t.updated + t.deleted }

// rowsBefore is how many rows the table had before the call.
func (t tableChanges) rowsBefore() int64 {
	if t.rowsAfter < 0 {
		return -1
	}
	return t.rowsAfter - int64(t.inserted) + int64(t.deleted)
}

// counts says what happened in a bot's words: "3 updated, 1 added".
func (t tableChanges) counts() string {
	var parts []string
	if t.updated > 0 {
		parts = append(parts, count(int64(t.updated))+" updated")
	}
	if t.inserted > 0 {
		parts = append(parts, count(int64(t.inserted))+" added")
	}
	if t.deleted > 0 {
		parts = append(parts, count(int64(t.deleted))+" removed")
	}
	if len(parts) == 0 {
		return "no rows changed"
	}
	return strings.Join(parts, ", ")
}

// byTable groups row changes per table, tables in the order first changed.
// Row counts afterwards are read without the guard: a table the caller
// could write, it can read.
func byTable(ctx context.Context, conn *sql.Conn, changes *changeLog, examples int) ([]tableChanges, error) {
	var out []tableChanges
	at := map[string]int{}
	err := changes.Each(func(c rowChange) error {
		i, ok := at[c.table]
		if !ok {
			i = len(out)
			at[c.table] = i
			out = append(out, tableChanges{table: c.table})
		}
		t := &out[i]
		switch c.op {
		case opInsert:
			t.inserted++
		case opUpdate:
			t.updated++
		default:
			t.deleted++
		}
		if len(t.examples) < examples {
			t.examples = append(t.examples, c.clipped())
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	for i := range out {
		n, err := rowCount(ctx, conn, out[i].table)
		if err != nil {
			return nil, err
		}
		out[i].rowsAfter = n
	}
	return out, nil
}

// rowCount counts a table's rows, -1 when it does not exist.
func rowCount(ctx context.Context, conn *sql.Conn, table string) (int64, error) {
	exists, err := store.TableExists(ctx, conn, table)
	if err != nil || !exists {
		return -1, err
	}
	var n int64
	if err := conn.QueryRowContext(ctx, `SELECT count(*) FROM `+sqlquote.Name(table)).Scan(&n); err != nil {
		return -1, obs.E(obs.Internal, "count rows of a changed table", err)
	}
	return n, nil
}

// clipped is the change with long values cut, for an example: an example
// shows a few characters of each value, and a call may change rows of
// 4 MB. A cut value keeps a digest of the whole, so values that differ
// still differ and equal ones stay equal.
func (c rowChange) clipped() rowChange {
	c.old, c.new = clipValues(c.old), clipValues(c.new)
	return c
}

const clipBytes = 256

func clipValues(vs []any) []any {
	if vs == nil {
		return nil
	}
	out := make([]any, len(vs))
	for i, v := range vs {
		switch x := v.(type) {
		case string:
			if len(x) > 2*clipBytes {
				sum := sha256.Sum256([]byte(x))
				v = x[:clipBytes] + "…" + hex.EncodeToString(sum[:8])
			}
		case []byte:
			if len(x) > 2*clipBytes {
				sum := sha256.Sum256(x)
				v = append(append([]byte{}, x[:clipBytes]...), sum[:8]...)
			}
		}
		out[i] = v
	}
	return out
}
