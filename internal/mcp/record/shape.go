package record

import (
	"context"
	"database/sql"
	"sort"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/sqlguard"
	"github.com/rafritts/veratheon-tyrant/internal/sqlquote"
)

// column is one column of a table as SQLite describes it.
type column struct {
	name, typ string
	pk        int // position in the primary key, from 1; 0 when not part of it
	notNull   bool
	hidden    int // 0 ordinary, 1 hidden in a virtual table, 2 and 3 generated
}

// foreignKey is one REFERENCES of a table: its columns, the table and
// columns they point at (none named means that table's primary key), and
// the actions other than the default.
type foreignKey struct {
	id       int // SQLite's number for it, as foreign_key_check reports it
	from     []string
	table    string
	to       []string
	onDelete string
	onUpdate string
}

// text is the key as SQL would say it, after the column it belongs to
// when it has one column, or as a table constraint when it has several.
func (k foreignKey) text() string {
	s := "references " + sqlquote.Name(k.table)
	if len(k.to) > 0 && k.to[0] != "" {
		s += "(" + joinNames(k.to) + ")"
	}
	if len(k.from) > 1 {
		s = "key (" + joinNames(k.from) + ") " + s
	}
	if k.onDelete != "" && k.onDelete != "NO ACTION" {
		s += " on delete " + strings.ToLower(k.onDelete)
	}
	if k.onUpdate != "" && k.onUpdate != "NO ACTION" {
		s += " on update " + strings.ToLower(k.onUpdate)
	}
	return s
}

// describe is the key with its columns named, for a refusal:
// "account references fin_accounts(id)".
func (k foreignKey) describe() string {
	if len(k.from) == 1 {
		return sqlquote.Name(k.from[0]) + " " + k.text()
	}
	return k.text()
}

func joinNames(ns []string) string {
	q := make([]string, len(ns))
	for i, n := range ns {
		q[i] = sqlquote.Name(n)
	}
	return strings.Join(q, ", ")
}

// tableShape is a table or view as the catalogue has it: its CREATE
// statement and those of its indexes, and its columns.
type tableShape struct {
	name    string
	view    bool
	sql     string
	indexes []string
	columns []column
	keys    []foreignKey
}

// columnsText is the shape's columns and foreign keys as one line.
func (t tableShape) columnsText() string { return shapeText(t.columns, t.keys) }

// text is the shape as kept in v_schema_changes: the CREATE statements.
func (t tableShape) text() string {
	return strings.Join(append([]string{t.sql}, t.indexes...), ";\n")
}

// readShapes reads the shape of every table and view, Veratheon's own
// included: a table renamed to a v_ name must show up as a rename, which
// checkRenames refuses, not as a drop. It is run only around statements
// that can change shape, and never while the guard is in force.
func readShapes(ctx context.Context, conn *sql.Conn) (map[string]tableShape, error) {
	rows, err := conn.QueryContext(ctx,
		`SELECT type, name, tbl_name, coalesce(sql, '') FROM sqlite_schema
		 WHERE type IN ('table', 'view', 'index') AND name NOT LIKE 'sqlite\_%' ESCAPE '\'
		 ORDER BY type DESC, name`)
	if err != nil {
		return nil, obs.E(obs.Internal, "read the catalogue", err)
	}
	out := map[string]tableShape{}
	type idx struct{ tbl, sql string }
	var indexes []idx
	for rows.Next() {
		var typ, name, tbl, text string
		if err := rows.Scan(&typ, &name, &tbl, &text); err != nil {
			rows.Close()
			return nil, obs.E(obs.Internal, "read the catalogue", err)
		}
		switch typ {
		case "index":
			if text != "" {
				indexes = append(indexes, idx{tbl, text})
			}
		default:
			out[name] = tableShape{name: name, view: typ == "view", sql: text}
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, obs.E(obs.Internal, "read the catalogue", err)
	}
	for _, i := range indexes {
		if t, ok := out[i.tbl]; ok {
			t.indexes = append(t.indexes, i.sql)
			out[i.tbl] = t
		}
	}
	for name, t := range out {
		sort.Strings(t.indexes)
		if t.columns, err = readColumns(ctx, conn, name); err != nil {
			return nil, err
		}
		if !t.view {
			if t.keys, err = readForeignKeys(ctx, conn, name); err != nil {
				return nil, err
			}
		}
		out[name] = t
	}
	return out, nil
}

// readColumns describes a table's columns, in order. It must not run while
// the guard is in force.
func readColumns(ctx context.Context, conn *sql.Conn, table string) ([]column, error) {
	rows, err := conn.QueryContext(ctx,
		`SELECT name, type, pk, "notnull", hidden FROM pragma_table_xinfo(?) ORDER BY cid`, table)
	if err != nil {
		return nil, obs.E(obs.Internal, "describe columns", err)
	}
	defer rows.Close()
	var out []column
	for rows.Next() {
		var c column
		if err := rows.Scan(&c.name, &c.typ, &c.pk, &c.notNull, &c.hidden); err != nil {
			return nil, obs.E(obs.Internal, "describe columns", err)
		}
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		return nil, obs.E(obs.Internal, "describe columns", err)
	}
	return out, nil
}

// readForeignKeys reads a table's REFERENCES, in the order declared. It
// must not run while the guard is in force.
func readForeignKeys(ctx context.Context, conn *sql.Conn, table string) ([]foreignKey, error) {
	rows, err := conn.QueryContext(ctx,
		`SELECT id, "table", "from", coalesce("to", ''), on_update, on_delete FROM pragma_foreign_key_list(?) ORDER BY id DESC, seq`, table)
	if err != nil {
		return nil, obs.E(obs.Internal, "describe foreign keys", err)
	}
	defer rows.Close()
	var out []foreignKey
	last := -1
	for rows.Next() {
		var id int
		var tbl, from, to, upd, del string
		if err := rows.Scan(&id, &tbl, &from, &to, &upd, &del); err != nil {
			return nil, obs.E(obs.Internal, "describe foreign keys", err)
		}
		if id != last {
			out = append(out, foreignKey{id: id, table: tbl, onDelete: del, onUpdate: upd})
			last = id
		}
		k := &out[len(out)-1]
		k.from = append(k.from, from)
		k.to = append(k.to, to)
	}
	if err := rows.Err(); err != nil {
		return nil, obs.E(obs.Internal, "describe foreign keys", err)
	}
	return out, nil
}

// shapeChange is one table or view whose shape a statement changed.
type shapeChange struct {
	kind          string // as in v_schema_changes
	table         string
	renamedTo     string
	before, after *tableShape
}

// droppedColumn reports whether the change removed a column.
func (c shapeChange) droppedColumn() bool {
	return c.kind == "alter_table" && c.before != nil && c.after != nil && len(c.after.columns) < len(c.before.columns)
}

// diffShapes compares the shapes before and after a statement. A rename is
// a table that went and one that came in a statement SQLite reported as an
// alteration of the one that went.
func diffShapes(before, after map[string]tableShape, eff sqlguard.Effects) []shapeChange {
	altered := map[string]bool{}
	reported := map[string]string{}
	for _, c := range eff.Changes {
		name := c.Table
		if name == "" {
			name = c.Name
		}
		if c.Kind == sqlguard.AlterTable {
			altered[name] = true
		}
		if _, ok := reported[name]; !ok {
			reported[name] = string(c.Kind)
		}
	}
	var gone, came []string
	for n := range before {
		if _, ok := after[n]; !ok {
			gone = append(gone, n)
		}
	}
	for n := range after {
		if _, ok := before[n]; !ok {
			came = append(came, n)
		}
	}
	sort.Strings(gone)
	sort.Strings(came)
	var out []shapeChange
	if len(gone) == 1 && len(came) == 1 && altered[gone[0]] {
		b, a := before[gone[0]], after[came[0]]
		out = append(out, shapeChange{kind: "rename_table", table: gone[0], renamedTo: came[0], before: &b, after: &a})
		gone, came = nil, nil
	}
	for _, n := range gone {
		b := before[n]
		kind := "drop_table"
		if b.view {
			kind = "drop_view"
		}
		out = append(out, shapeChange{kind: kind, table: n, before: &b})
	}
	for _, n := range came {
		a := after[n]
		kind := "create_table"
		if a.view {
			kind = "create_view"
		}
		out = append(out, shapeChange{kind: kind, table: n, after: &a})
	}
	var both []string
	for n := range after {
		if b, ok := before[n]; ok && b.text() != after[n].text() {
			both = append(both, n)
		}
	}
	sort.Strings(both)
	for _, n := range both {
		b, a := before[n], after[n]
		kind := reported[n]
		if kind == "" || kind == string(sqlguard.CreateTable) {
			kind = "alter_table"
		}
		out = append(out, shapeChange{kind: kind, table: n, before: &b, after: &a})
	}
	return out
}

// shapeText is a table's columns as one line, "id INTEGER key, account
// INTEGER references fin_accounts(id)", a key of several columns last.
func shapeText(cols []column, keys []foreignKey) string {
	parts := make([]string, 0, len(cols))
	for _, c := range cols {
		if c.hidden == 1 {
			continue
		}
		parts = append(parts, columnText(c, keys))
	}
	for _, k := range keys {
		if len(k.from) > 1 {
			parts = append(parts, k.text())
		}
	}
	return strings.Join(parts, ", ")
}

// columnText is one column: name, type, key, required, and the foreign
// key it alone makes.
func columnText(c column, keys []foreignKey) string {
	p := sqlquote.Name(c.name)
	if c.typ != "" {
		p += " " + c.typ
	}
	if c.pk > 0 {
		p += " key"
	}
	if c.notNull && c.pk == 0 {
		p += " required"
	}
	for _, k := range keys {
		if len(k.from) == 1 && k.from[0] == c.name {
			p += " " + k.text()
		}
	}
	return p
}
