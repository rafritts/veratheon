package store

import (
	"context"
	"database/sql"
	"strings"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

// RowHistory returns the changes recorded for one row of a table, newest
// first, at most limit. keys are the forms its key may have been kept in
// ({"id":42}, {"id":"42"}); any of them matches.
func RowHistory(ctx context.Context, conn *sql.Conn, table string, keys []string, limit int) ([]RowChange, error) {
	if len(keys) == 0 {
		return nil, nil
	}
	args := []any{table}
	for _, k := range keys {
		args = append(args, k)
	}
	rows, err := conn.QueryContext(ctx,
		`SELECT tbl, op, row_key, coalesce(old_values, ''), coalesce(new_values, ''), coalesce(principal_id, ''),
		        coalesce(request_id, ''), stmt, at, coalesce((SELECT w.why FROM v_sql_writes w WHERE w.id = r.change_id), ''),
		        coalesce(change_id, 0)
		 FROM v_row_changes r WHERE tbl = ? AND row_key IN (?`+strings.Repeat(", ?", len(keys)-1)+`)
		 ORDER BY at DESC, id DESC LIMIT ?`, append(args, limit)...)
	if err != nil {
		return nil, obs.E(obs.Internal, "list a row's changes", err)
	}
	defer rows.Close()
	var out []RowChange
	for rows.Next() {
		var c RowChange
		var at string
		if err := rows.Scan(&c.Table, &c.Op, &c.Key, &c.Old, &c.New, &c.PrincipalID, &c.RequestID, &c.Stmt, &at, &c.Why, &c.ChangeID); err != nil {
			return nil, obs.E(obs.Internal, "read a row change", err)
		}
		if c.At, err = ParseTime(at); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		return nil, obs.E(obs.Internal, "list a row's changes", err)
	}
	return out, nil
}

// TableCall is one call's changes to the rows of a table.
type TableCall struct {
	PrincipalID string
	RequestID   string
	At          time.Time
	Inserted    int
	Updated     int
	Deleted     int
	Statement   string // the call's SQL as v_sql_writes kept it; "" when not kept
	Why         string // the call's why; "" when none was sent or it was not kept
	ChangeID    int64  // the call's v_sql_writes row, what record op=undo takes as change; 0 when not kept
}

// TableCalls returns the calls that changed rows of a table, newest first,
// from offset, at most limit, and how many there are.
func TableCalls(ctx context.Context, conn *sql.Conn, table string, offset, limit int) ([]TableCall, int, error) {
	var total int
	if err := conn.QueryRowContext(ctx,
		`SELECT count(*) FROM (SELECT 1 FROM v_row_changes WHERE tbl = ? GROUP BY principal_id, request_id, at)`, table).Scan(&total); err != nil {
		return nil, 0, obs.E(obs.Internal, "count a table's changing calls", err)
	}
	rows, err := conn.QueryContext(ctx,
		`SELECT coalesce(c.principal_id, ''), coalesce(c.request_id, ''), c.at, c.ins, c.upd, c.del,
		        coalesce((SELECT w.statement FROM v_sql_writes w WHERE w.principal_id = c.principal_id AND w.request_id = c.request_id
		                  ORDER BY w.id DESC LIMIT 1), ''),
		        coalesce((SELECT w.why FROM v_sql_writes w WHERE w.principal_id = c.principal_id AND w.request_id = c.request_id
		                  ORDER BY w.id DESC LIMIT 1), ''),
		        coalesce(c.change, 0)
		 FROM (SELECT principal_id, request_id, at, sum(op = 'insert') AS ins, sum(op = 'update') AS upd, sum(op = 'delete') AS del,
		              max(id) AS last, max(change_id) AS change
		       FROM v_row_changes WHERE tbl = ? GROUP BY principal_id, request_id, at) c
		 ORDER BY c.at DESC, c.last DESC LIMIT ? OFFSET ?`, table, limit, offset)
	if err != nil {
		return nil, 0, obs.E(obs.Internal, "list a table's changing calls", err)
	}
	defer rows.Close()
	var out []TableCall
	for rows.Next() {
		var c TableCall
		var at string
		if err := rows.Scan(&c.PrincipalID, &c.RequestID, &at, &c.Inserted, &c.Updated, &c.Deleted, &c.Statement, &c.Why, &c.ChangeID); err != nil {
			return nil, 0, obs.E(obs.Internal, "read a table's changing call", err)
		}
		if c.At, err = ParseTime(at); err != nil {
			return nil, 0, err
		}
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, obs.E(obs.Internal, "list a table's changing calls", err)
	}
	return out, total, nil
}

// SchemaChanges returns every change of shape to a table, under its name
// or as the target of a rename, newest first, at most limit.
func SchemaChanges(ctx context.Context, conn *sql.Conn, table string, limit int) ([]SchemaChange, error) {
	rows, err := conn.QueryContext(ctx,
		`SELECT tbl, kind, renamed_to, coalesce(shape_before, ''), coalesce(shape_after, ''), marked_copy,
		        coalesce(principal_id, ''), coalesce(request_id, ''), at, why
		 FROM v_schema_changes WHERE tbl = ? OR renamed_to = ? ORDER BY at DESC, id DESC LIMIT ?`, table, table, limit)
	if err != nil {
		return nil, obs.E(obs.Internal, "list a table's changes of shape", err)
	}
	defer rows.Close()
	var out []SchemaChange
	for rows.Next() {
		var c SchemaChange
		var at string
		if err := rows.Scan(&c.Table, &c.Kind, &c.RenamedTo, &c.Before, &c.After, &c.MarkedCopy,
			&c.PrincipalID, &c.RequestID, &at, &c.Why); err != nil {
			return nil, obs.E(obs.Internal, "read a change of shape", err)
		}
		if c.At, err = ParseTime(at); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		return nil, obs.E(obs.Internal, "list a table's changes of shape", err)
	}
	return out, nil
}
