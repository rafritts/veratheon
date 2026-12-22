package record

import (
	"context"
	"database/sql"
	"sort"
	"strings"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/sqlquote"
	"github.com/rafritts/veratheon-tyrant/internal/store"
)

// Taking a change back from row history. Each row the change touched is
// reduced to what it was before the change and what the change left; a
// row changed twice in the change, or given a new key, is one row. A row
// is put back only if it is still exactly as the change left it and no
// later change touched it: anything else has moved on and is left alone.

// netRow is one row a change touched: before it and after it.
type netRow struct {
	table               string
	before, after       *jsonRow // nil: the row was not there
	beforeKey, afterKey *jsonRow
	first, last         int64 // the row changes, by id
}

func (r netRow) label() string {
	if r.after != nil {
		return r.table + " " + keyLabel(r.afterKey)
	}
	return r.table + " " + keyLabel(r.beforeKey)
}

// netRows reduces a change's row changes to one netRow per row.
func netRows(changes []store.RowChange) ([]netRow, error) {
	var out []*netRow
	at := map[string]*netRow{} // table and key the row has now
	id := func(t string, k *jsonRow) string { return t + "\x00" + k.encode() }
	for _, c := range changes {
		key, err := decodeRow(c.Key)
		if err != nil {
			return nil, err
		}
		old, err := decodeRow(c.Old)
		if err != nil {
			return nil, err
		}
		nw, err := decodeRow(c.New)
		if err != nil {
			return nil, err
		}
		r := at[id(c.Table, key)]
		if r == nil || (c.Op == "insert" && r.after != nil) {
			r = &netRow{table: c.Table, before: old, first: c.ID}
			if old != nil {
				r.beforeKey = key
			}
			out = append(out, r)
		}
		r.last = c.ID
		switch c.Op {
		case "insert":
			r.after, r.afterKey = nw, key
		case "delete":
			r.after, r.afterKey = nil, key
		default:
			nk := keyOfRow(key.names, nw, key)
			delete(at, id(c.Table, key))
			r.after, r.afterKey = nw, nk
		}
		at[id(c.Table, r.afterKey)] = r
	}
	var net []netRow
	for _, r := range out {
		switch {
		case r.before == nil && r.after == nil:
		case r.before != nil && r.after != nil && r.before.encode() == r.after.encode() && r.beforeKey.encode() == r.afterKey.encode():
		default:
			net = append(net, *r)
		}
	}
	return net, nil
}

// movedOn is a row left alone, and why.
type movedOn struct {
	row      netRow
	why      string
	by       string // principal id of the later change, "" when not known
	at       time.Time
	changeID int64
}

// checkMovedOn reports why a row cannot be put back, or nil. lastID is
// the last row change of the change being taken back.
func (s *session) checkMovedOn(ctx context.Context, r netRow, lastID int64) (*movedOn, error) {
	conn := s.tx.Conn
	keys := []string{r.afterKey.encode()}
	if r.beforeKey != nil && r.beforeKey.encode() != keys[0] {
		keys = append(keys, r.beforeKey.encode())
	}
	later, err := store.RowChangesAfter(ctx, conn, r.table, lastID, keys, 1)
	if err != nil {
		return nil, err
	}
	if len(later) > 0 {
		l := later[0]
		return &movedOn{row: r, why: "changed since", by: l.PrincipalID, at: l.At, changeID: l.ChangeID}, nil
	}
	exists, err := store.TableExists(ctx, conn, r.table)
	if err != nil || !exists {
		return &movedOn{row: r, why: "the table is gone"}, err
	}
	cols, err := readColumns(ctx, conn, r.table)
	if err != nil {
		return nil, err
	}
	sample := r.after
	if sample == nil {
		sample = r.before
	}
	if !sameColumns(cols, sample.names) {
		return &movedOn{row: r, why: "the table's shape has changed since"}, nil
	}
	if r.after != nil {
		cur, err := currentRow(ctx, conn, r.table, r.afterKey, r.after.names)
		if err != nil {
			return nil, err
		}
		if cur == nil || cur.encode() != r.after.encode() {
			return &movedOn{row: r, why: "it is not as that change left it (changed where history was not kept)"}, nil
		}
	}
	if r.before != nil && (r.after == nil || r.beforeKey.encode() != r.afterKey.encode()) {
		cur, err := currentRow(ctx, conn, r.table, r.beforeKey, r.before.names)
		if err != nil {
			return nil, err
		}
		if cur != nil {
			return &movedOn{row: r, why: "another row now has its key"}, nil
		}
	}
	return nil, nil
}

func sameColumns(cols []column, names []string) bool {
	var visible []string
	for _, c := range cols {
		if c.hidden == 0 {
			visible = append(visible, c.name)
		}
	}
	if len(visible) != len(names) {
		return false
	}
	for i := range names {
		if !strings.EqualFold(visible[i], names[i]) {
			return false
		}
	}
	return true
}

// currentRow reads the row at key as row history would keep it; nil when
// there is none. It reads the service's own query, not the bot's.
func currentRow(ctx context.Context, conn *sql.Conn, table string, key *jsonRow, names []string) (*jsonRow, error) {
	cols := make([]string, len(names))
	for i, n := range names {
		cols[i] = sqlquote.Name(n)
	}
	where, args := keyWhere(key)
	rows, err := conn.QueryContext(ctx, `SELECT `+strings.Join(cols, ", ")+` FROM `+sqlquote.Name(table)+` WHERE `+where+` LIMIT 1`, args...)
	if err != nil {
		return nil, obs.E(obs.Internal, "read a row to put back", err)
	}
	defer rows.Close()
	if !rows.Next() {
		return nil, rows.Err()
	}
	vals := make([]any, len(names))
	ptrs := make([]any, len(names))
	for i := range vals {
		ptrs[i] = &vals[i]
	}
	if err := rows.Scan(ptrs...); err != nil {
		return nil, obs.E(obs.Internal, "read a row to put back", err)
	}
	return &jsonRow{names: names, vals: vals}, nil
}

// step is one statement that puts one row back.
type step struct {
	row  netRow
	q    string
	args []any
	what string // as a dry run says it
}

// steps are the statements that put rows back, in an order foreign keys
// accept: rows a change removed come back first, parents before children;
// changed rows go back next; rows it added go last, children before
// parents. depth is how far down the foreign keys a table is.
func undoSteps(rows []netRow, depth func(string) int) []step {
	var restore, revert, remove []step
	for _, r := range rows {
		t := sqlquote.Name(r.table)
		switch {
		case r.after == nil:
			names, vals := insertColumns(r.before, r.beforeKey)
			restore = append(restore, step{row: r, q: `INSERT INTO ` + t + ` (` + strings.Join(names, ", ") + `) VALUES (` + marks(len(vals)) + `)`,
				args: vals, what: "put back, as it was: " + rowText(r.before.names, r.before.vals)})
		case r.before == nil:
			where, args := keyWhere(r.afterKey)
			remove = append(remove, step{row: r, q: `DELETE FROM ` + t + ` WHERE ` + where, args: args, what: "removed again: it was added by that change"})
		default:
			sets := make([]string, len(r.before.names))
			for i, n := range r.before.names {
				sets[i] = sqlquote.Name(n) + " = ?"
			}
			where, kargs := keyWhere(r.afterKey)
			revert = append(revert, step{row: r, q: `UPDATE ` + t + ` SET ` + strings.Join(sets, ", ") + ` WHERE ` + where,
				args: append(append([]any{}, r.before.vals...), kargs...), what: diffText(r.after, r.before)})
		}
	}
	for i, j := 0, len(remove)-1; i < j; i, j = i+1, j-1 {
		remove[i], remove[j] = remove[j], remove[i]
	}
	sort.SliceStable(restore, func(i, j int) bool { return depth(restore[i].row.table) < depth(restore[j].row.table) })
	sort.SliceStable(remove, func(i, j int) bool { return depth(remove[i].row.table) > depth(remove[j].row.table) })
	return append(append(restore, revert...), remove...)
}

// insertColumns are the columns and values that put a removed row back,
// with its rowid when rows are named by rowid.
func insertColumns(row, key *jsonRow) ([]string, []any) {
	var names []string
	var vals []any
	if key != nil && len(key.names) == 1 && key.names[0] == "rowid" {
		names, vals = append(names, "rowid"), append(vals, key.vals[0])
	}
	for i, n := range row.names {
		names = append(names, sqlquote.Name(n))
		vals = append(vals, row.vals[i])
	}
	return names, vals
}

func marks(n int) string { return strings.TrimSuffix(strings.Repeat("?, ", n), ", ") }

// diffText is what putting a changed row back does: each column from what
// it is to what it was.
func diffText(from, to *jsonRow) string {
	var parts []string
	for i, n := range to.names {
		v, _ := from.value(n)
		if !same(v, to.vals[i]) {
			parts = append(parts, n+" "+literal(v, 30)+" → "+literal(to.vals[i], 30))
		}
	}
	if len(parts) > 4 {
		parts = append(parts[:4], "and "+plural(len(parts)-4, "more column"))
	}
	return "back to before: " + strings.Join(parts, ", ")
}

// fkDepth returns how far down foreign keys each table is: 0 for a table
// that refers to no other, one more than the deepest table it refers to.
// A cycle counts once.
func fkDepth(ctx context.Context, conn *sql.Conn) func(string) int {
	memo := map[string]int{}
	var depth func(t string, seen map[string]bool) int
	depth = func(t string, seen map[string]bool) int {
		if d, ok := memo[t]; ok {
			return d
		}
		if seen[t] {
			return 0
		}
		seen[t] = true
		d := 0
		rows, err := conn.QueryContext(ctx, `SELECT DISTINCT "table" FROM pragma_foreign_key_list(?)`, t)
		if err == nil {
			var parents []string
			for rows.Next() {
				var p string
				if rows.Scan(&p) == nil && p != t {
					parents = append(parents, p)
				}
			}
			rows.Close()
			for _, p := range parents {
				d = max(d, depth(p, seen)+1)
			}
		}
		memo[t] = d
		return d
	}
	return func(t string) int { return depth(t, map[string]bool{}) }
}
