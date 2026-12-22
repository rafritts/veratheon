package refs

import (
	"context"
	"database/sql"
	"strconv"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/sqlquote"
)

// RowKey is the column that names a row of table in a #table/key
// reference: its one-column primary key, or rowid when it has none or
// several.
func RowKey(ctx context.Context, conn *sql.Conn, table string) (string, error) {
	rows, err := conn.QueryContext(ctx, `SELECT name FROM pragma_table_info(?) WHERE pk > 0`, table)
	if err != nil {
		return "", obs.E(obs.Internal, "read table key", err)
	}
	defer rows.Close()
	var keys []string
	for rows.Next() {
		var k string
		if err := rows.Scan(&k); err != nil {
			return "", obs.E(obs.Internal, "read table key", err)
		}
		keys = append(keys, k)
	}
	if err := rows.Err(); err != nil {
		return "", obs.E(obs.Internal, "read table key", err)
	}
	if len(keys) != 1 {
		return "rowid", nil
	}
	return keys[0], nil
}

// RowExists reports whether table has a row whose key column is id, typed
// as RowSelect types it. It is the service's own query: whether the caller
// may read the table is checked before, by whoever asks.
func RowExists(ctx context.Context, conn *sql.Conn, table, key, id string) (bool, error) {
	var v any = id
	if n, err := strconv.ParseInt(id, 10, 64); err == nil {
		v = n
	}
	var one int
	err := conn.QueryRowContext(ctx, "SELECT 1 FROM "+sqlquote.Name(table)+" WHERE "+sqlquote.Name(key)+" = ? LIMIT 1", v).Scan(&one)
	switch {
	case err == sql.ErrNoRows:
		return false, nil
	case err != nil:
		return false, obs.E(obs.Internal, "check that a row exists", err)
	}
	return true, nil
}

// HasRowid reports whether table has a rowid: every table but one made
// WITHOUT ROWID.
func HasRowid(ctx context.Context, conn *sql.Conn, table string) (bool, error) {
	var n int
	err := conn.QueryRowContext(ctx, `SELECT count(*) FROM sqlite_schema WHERE type = 'table' AND name = ? AND upper(sql) LIKE '%WITHOUT ROWID%'`, table).Scan(&n)
	if err != nil {
		return false, obs.E(obs.Internal, "check whether a table has a rowid", err)
	}
	return n == 0, nil
}

// RowSelect is the SELECT a bot sends with record op=sql to read exactly
// the row a #table/key reference names: a number as it is, anything else
// quoted.
func RowSelect(table, key, id string) string {
	v := id
	if _, err := strconv.ParseInt(id, 10, 64); err != nil {
		v = sqlquote.String(id)
	}
	return "SELECT * FROM " + sqlquote.Name(table) + " WHERE " + sqlquote.Name(key) + " = " + v
}

// TableSelect is the SELECT that reads the first rows of a table.
func TableSelect(table string) string {
	return "SELECT * FROM " + sqlquote.Name(table) + " LIMIT 20"
}
