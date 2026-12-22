package comment

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/sqlquote"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// shape is what a reference to a table shows: its columns, its size, and
// the column that names a row, "" when rows are named by rowid.
type shape struct {
	cols []string
	key  string
	rows int
}

func tableShape(ctx context.Context, tx *workspace.Tx, table string) (shape, error) {
	var s shape
	rows, err := tx.Conn.QueryContext(ctx, `SELECT name, pk FROM pragma_table_info(?) ORDER BY cid`, table)
	if err != nil {
		return s, obs.E(obs.Internal, "read table columns", err)
	}
	keys := 0
	for rows.Next() {
		var name string
		var pk int
		if err := rows.Scan(&name, &pk); err != nil {
			rows.Close()
			return s, obs.E(obs.Internal, "read table column", err)
		}
		s.cols = append(s.cols, name)
		if pk > 0 {
			keys++
			s.key = name
		}
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return s, obs.E(obs.Internal, "read table columns", err)
	}
	if keys != 1 {
		s.key = ""
	}
	if err := tx.Conn.QueryRowContext(ctx, `SELECT count(*) FROM `+sqlquote.Ident(table)).Scan(&s.rows); err != nil {
		return s, obs.E(obs.Internal, "count table rows", err)
	}
	return s, nil
}

// tableRow is one row as "col value · col value", found by the table's
// one-column key or, without one, by rowid.
func tableRow(ctx context.Context, tx *workspace.Tx, table string, s shape, id string) (string, bool, error) {
	key := "rowid"
	if s.key != "" {
		key = sqlquote.Ident(s.key)
	}
	rows, err := tx.Conn.QueryContext(ctx, `SELECT * FROM `+sqlquote.Ident(table)+` WHERE `+key+` = ? LIMIT 1`, id)
	if err != nil {
		return "", false, obs.E(obs.Internal, "read referenced row", err)
	}
	defer rows.Close()
	cols, err := rows.Columns()
	if err != nil {
		return "", false, obs.E(obs.Internal, "read referenced row", err)
	}
	if !rows.Next() {
		return "", false, rows.Err()
	}
	vals := make([]sql.NullString, len(cols))
	ptrs := make([]any, len(cols))
	for i := range vals {
		ptrs[i] = &vals[i]
	}
	if err := rows.Scan(ptrs...); err != nil {
		return "", false, obs.E(obs.Internal, "read referenced row", err)
	}
	parts := make([]string, len(cols))
	for i, c := range cols {
		v := "null"
		if vals[i].Valid {
			v = vals[i].String
		}
		parts[i] = fmt.Sprintf("%s %s", c, v)
	}
	return strings.Join(parts, " · "), true, nil
}
