package store

import (
	"context"
	"database/sql"
	"strings"

	"github.com/rafritts/veratheon/internal/limits"
	"github.com/rafritts/veratheon/internal/obs"
	"github.com/rafritts/veratheon/internal/sqlquote"
)

// ReindexTable indexes a bot table's rows whole, and its columns as part
// of the table's own entry. A table past limits.SearchTableRows is marked
// too big and none of its rows are indexed. A name that is not a table
// (a view, or gone) leaves the row index.
func ReindexTable(ctx context.Context, conn *sql.Conn, name string) error {
	var typ string
	err := conn.QueryRowContext(ctx, `SELECT type FROM sqlite_schema WHERE name = ?`, name).Scan(&typ)
	if err != nil && err != sql.ErrNoRows {
		return obs.E(obs.Internal, "look up table to index", err)
	}
	if typ != "table" {
		if err := DropTableIndex(ctx, conn, name); err != nil {
			return err
		}
		if typ == "" {
			return nil
		}
		return RefreshTableItem(ctx, conn, name)
	}
	if _, err := conn.ExecContext(ctx, `INSERT OR IGNORE INTO v_search_tables (name) VALUES (?)`, name); err != nil {
		return obs.E(obs.Internal, "number indexed table", err)
	}
	t := &rowTable{}
	if err := conn.QueryRowContext(ctx, `SELECT tno FROM v_search_tables WHERE name = ?`, name).Scan(&t.tno); err != nil {
		return obs.E(obs.Internal, "number indexed table", err)
	}
	if err := clearRowRange(ctx, conn, t.tno); err != nil {
		return err
	}
	if err := t.describe(ctx, conn, name); err != nil {
		return err
	}
	if err := conn.QueryRowContext(ctx, `SELECT count(*) FROM `+sqlquote.Ident(name)).Scan(&t.rows); err != nil {
		return obs.E(obs.Internal, "count rows to index", err)
	}
	t.state = RowsIndexed
	if t.rows > limits.SearchTableRows {
		t.state = RowsTooBig
	} else if err := t.indexAll(ctx, conn, name); err != nil {
		return err
	}
	if _, err := conn.ExecContext(ctx, `UPDATE v_search_tables SET rows = ?, state = ? WHERE tno = ?`, t.rows, t.state, t.tno); err != nil {
		return obs.E(obs.Internal, "count indexed rows", err)
	}
	return RefreshTableItem(ctx, conn, name)
}

// indexAll inserts every row. Values are read as expressions (+"col") so
// the driver returns them as stored, as the pre-update hook does, and a
// row reads the same in both.
func (t *rowTable) indexAll(ctx context.Context, conn *sql.Conn, name string) error {
	cols, err := TableColumns(ctx, conn, name)
	if err != nil {
		return err
	}
	exprs := make([]string, len(cols))
	for i, c := range cols {
		exprs[i] = "+" + sqlquote.Ident(c)
	}
	var (
		rows *sql.Rows
		qerr error
	)
	if t.keyed {
		rows, qerr = conn.QueryContext(ctx, `SELECT 0, `+strings.Join(exprs, ", ")+` FROM `+sqlquote.Ident(name))
	} else {
		rows, qerr = conn.QueryContext(ctx, `SELECT rowid, `+strings.Join(exprs, ", ")+` FROM `+sqlquote.Ident(name))
	}
	if qerr != nil {
		return obs.E(obs.Internal, "read rows to index", qerr)
	}
	defer rows.Close()
	ins, err := conn.PrepareContext(ctx, `INSERT INTO v_search_rows (rowid, text) VALUES (?, ?)`)
	if err != nil {
		return obs.E(obs.Internal, "prepare row index", err)
	}
	defer ins.Close()
	var rowid int64
	vals := make([]any, len(cols))
	dest := make([]any, len(cols)+1)
	dest[0] = &rowid
	for i := range vals {
		dest[i+1] = &vals[i]
	}
	for rows.Next() {
		if err := rows.Scan(dest...); err != nil {
			return obs.E(obs.Internal, "read row to index", err)
		}
		id, _, err := t.id(ctx, conn, rowid, vals, true)
		if err != nil {
			return err
		}
		if _, err := ins.ExecContext(ctx, id, RowText(vals)); err != nil {
			return obs.E(obs.Internal, "index row", err)
		}
	}
	if err := rows.Err(); err != nil {
		return obs.E(obs.Internal, "read rows to index", err)
	}
	return nil
}

// TableColumns names a table's or view's columns in order, generated ones
// included, as the pre-update hook counts them.
func TableColumns(ctx context.Context, conn *sql.Conn, name string) ([]string, error) {
	rows, err := conn.QueryContext(ctx, `SELECT name FROM pragma_table_xinfo(?) ORDER BY cid`, name)
	if err != nil {
		return nil, obs.E(obs.Internal, "describe columns", err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			return nil, obs.E(obs.Internal, "describe columns", err)
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

// RefreshTableItem puts a table's column names in its entry, so find finds
// a table by a column.
func RefreshTableItem(ctx context.Context, conn *sql.Conn, name string) error {
	cols, err := TableColumns(ctx, conn, name)
	if err != nil {
		return err
	}
	extra := strings.Join(cols, " ")
	res, err := conn.ExecContext(ctx, `UPDATE v_search_entries SET extra = ? WHERE kind = 'table' AND key = ? AND extra <> ?`, extra, name, extra)
	if err != nil {
		return obs.E(obs.Internal, "index table columns", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil
	}
	// The trigger on v_tables writes the entry's text again.
	if _, err := conn.ExecContext(ctx, `UPDATE v_tables SET description = description WHERE name = ?`, name); err != nil {
		return obs.E(obs.Internal, "index table columns", err)
	}
	return nil
}

// DropTableIndex takes a table's rows out of the index.
func DropTableIndex(ctx context.Context, conn *sql.Conn, name string) error {
	var tno int64
	err := conn.QueryRowContext(ctx, `SELECT tno FROM v_search_tables WHERE name = ?`, name).Scan(&tno)
	if err == sql.ErrNoRows {
		return nil
	}
	if err != nil {
		return obs.E(obs.Internal, "read indexed table", err)
	}
	if err := clearRowRange(ctx, conn, tno); err != nil {
		return err
	}
	if _, err := conn.ExecContext(ctx, `DELETE FROM v_search_tables WHERE tno = ?`, tno); err != nil {
		return obs.E(obs.Internal, "unindex table", err)
	}
	return nil
}

// RenameTableIndex carries a table's indexed rows to its new name.
func RenameTableIndex(ctx context.Context, conn *sql.Conn, from, to string) error {
	if err := DropTableIndex(ctx, conn, to); err != nil {
		return err
	}
	if _, err := conn.ExecContext(ctx, `UPDATE v_search_tables SET name = ? WHERE name = ?`, to, from); err != nil {
		return obs.E(obs.Internal, "rename indexed table", err)
	}
	return nil
}

// IndexedTable is one bot table as the row index has it.
type IndexedTable struct {
	TNo   int64
	Name  string
	Rows  int64
	State string
}

// IndexedTables lists the row index's tables by name.
func IndexedTables(ctx context.Context, conn *sql.Conn) ([]IndexedTable, error) {
	rows, err := conn.QueryContext(ctx, `SELECT tno, name, rows, state FROM v_search_tables ORDER BY name`)
	if err != nil {
		return nil, obs.E(obs.Internal, "list indexed tables", err)
	}
	defer rows.Close()
	var out []IndexedTable
	for rows.Next() {
		var t IndexedTable
		if err := rows.Scan(&t.TNo, &t.Name, &t.Rows, &t.State); err != nil {
			return nil, obs.E(obs.Internal, "list indexed tables", err)
		}
		out = append(out, t)
	}
	return out, rows.Err()
}
