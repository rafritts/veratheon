package record

import (
	"context"
	"database/sql"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

// Column is one column of a table as a page shows it.
type Column struct {
	Name    string
	Type    string
	Key     int // position in the primary key, from 1; 0 when not part of it
	NotNull bool
}

// Shape is a table's or view's shape for a door that shows it as data:
// its columns, the CREATE statements of its indexes, its exact row count,
// and the column that names one row in a reference (#leads/42), "" when
// rows are named by rowid.
type Shape struct {
	Name    string
	View    bool
	Columns []Column
	Indexes []string
	Rows    int64
	RowKey  string
}

// ShapeOf reads a bot table's shape; found is false when there is no such
// table, and always for Veratheon's own tables, which no door shows. It
// reads the catalogue, never the caller's text, so it runs without the
// guard; the caller must have decided the table may be shown.
func ShapeOf(ctx context.Context, conn *sql.Conn, table string) (Shape, bool, error) {
	if reservedName(table) {
		return Shape{}, false, nil
	}
	sh := Shape{Name: table}
	var typ string
	err := conn.QueryRowContext(ctx, `SELECT type FROM sqlite_schema WHERE name = ? AND type IN ('table', 'view')`, table).Scan(&typ)
	if err == sql.ErrNoRows {
		return Shape{}, false, nil
	}
	if err != nil {
		return Shape{}, false, obs.E(obs.Internal, "look a table up", err)
	}
	sh.View = typ == "view"
	cols, err := readColumns(ctx, conn, table)
	if err != nil {
		return Shape{}, false, err
	}
	keys := 0
	for _, c := range cols {
		if c.hidden == 1 {
			continue
		}
		sh.Columns = append(sh.Columns, Column{Name: c.name, Type: c.typ, Key: c.pk, NotNull: c.notNull})
		if c.pk > 0 {
			keys++
			sh.RowKey = c.name
		}
	}
	if keys != 1 {
		sh.RowKey = ""
	}
	rows, err := conn.QueryContext(ctx, `SELECT sql FROM sqlite_schema WHERE type = 'index' AND tbl_name = ? AND sql IS NOT NULL ORDER BY name`, table)
	if err != nil {
		return Shape{}, false, obs.E(obs.Internal, "list a table's indexes", err)
	}
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			rows.Close()
			return Shape{}, false, obs.E(obs.Internal, "read an index", err)
		}
		sh.Indexes = append(sh.Indexes, s)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return Shape{}, false, obs.E(obs.Internal, "list a table's indexes", err)
	}
	if sh.Rows, err = rowCount(ctx, conn, table); err != nil {
		return Shape{}, false, err
	}
	return sh, true, nil
}

// KeyJSON is a row's key as v_row_changes keeps it: {"id":42} for a table
// keyed by one column, {"rowid":42} for one keyed by rowid.
func KeyJSON(column string, value any) string {
	if column == "" {
		column = "rowid"
	}
	return jsonObject([]string{column}, []any{value})
}

// JSONValue is a stored value as JSON carries it: a blob as its hex.
func JSONValue(v any) any { return jsonValue(v) }

func reservedName(n string) bool {
	low := strings.ToLower(n)
	return strings.HasPrefix(low, "v_") || strings.HasPrefix(low, "sqlite_") || strings.HasPrefix(low, "pragma_")
}

// KeyObject is a key of several columns as v_row_changes keeps it:
// {"region":"eu","n":3}, the columns in key order.
func KeyObject(names []string, values []any) string { return jsonObject(names, values) }

// Reference is one REFERENCES of a table: its columns name a row of Table
// by To, that table's primary key when To holds "".
type Reference struct {
	Columns []string
	Table   string
	To      []string
}

// References reads a table's REFERENCES, in the order declared, for a page
// that offers a parent's keys.
func References(ctx context.Context, conn *sql.Conn, table string) ([]Reference, error) {
	ks, err := readForeignKeys(ctx, conn, table)
	out := make([]Reference, len(ks))
	for i, k := range ks {
		out[len(ks)-1-i] = Reference{Columns: k.from, Table: k.table, To: k.to}
	}
	return out, err
}
