package store

import (
	"context"
	"database/sql"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

// RowChange is one row of v_row_changes: one changed row of a bot table.
type RowChange struct {
	Table       string
	Op          string // insert, update, delete
	Key         string // JSON
	Old, New    string // JSON objects; "" for none
	PrincipalID string
	RequestID   string
	Stmt        int
	At          time.Time
	ChangeID    int64  // the v_sql_writes row of the call
	ID          int64  // set when read back
	Why         string // the call's why, read back from its v_sql_writes row; not written here
}

// InsertRowChanges records changed rows, all with one prepared statement.
func InsertRowChanges(ctx context.Context, conn *sql.Conn, changes []RowChange) error {
	if len(changes) == 0 {
		return nil
	}
	st, err := conn.PrepareContext(ctx,
		`INSERT INTO v_row_changes (tbl, op, row_key, old_values, new_values, principal_id, request_id, stmt, at, change_id)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`)
	if err != nil {
		return obs.E(obs.Internal, "prepare row change insert", err)
	}
	defer st.Close()
	for _, c := range changes {
		if _, err := st.ExecContext(ctx, c.Table, c.Op, c.Key, nullString(c.Old), nullString(c.New),
			nullString(c.PrincipalID), nullString(c.RequestID), c.Stmt, FormatTime(c.At), nullID(c.ChangeID)); err != nil {
			return obs.E(obs.Internal, "insert row change", err)
		}
	}
	return nil
}

// TableActivity is a summary of the row changes to a table: how many
// calls, how many rows, and the latest call.
type TableActivity struct {
	Calls      int
	Rows       int
	LastBy     string // principal id
	LastAt     time.Time
	LastRows   int
	LastOps    string // "update", or "insert, delete"
	LastCallID string // the request id of the latest call
}

// RowActivitySince summarises the row changes to a table after
// since. A zero since means all of them. Calls are counted by request id.
func RowActivitySince(ctx context.Context, conn *sql.Conn, table string, since time.Time) (TableActivity, error) {
	var a TableActivity
	from := FormatTime(since)
	if since.IsZero() {
		from = ""
	}
	err := conn.QueryRowContext(ctx,
		`SELECT count(DISTINCT coalesce(principal_id, '') || '|' || coalesce(request_id, '') || '|' || at), count(*)
		 FROM v_row_changes WHERE tbl = ? AND at > ?`, table, from).Scan(&a.Calls, &a.Rows)
	if err != nil {
		return a, obs.E(obs.Internal, "summarise row changes", err)
	}
	if a.Rows == 0 {
		return a, nil
	}
	var by, rid sql.NullString
	var at string
	err = conn.QueryRowContext(ctx,
		`SELECT principal_id, request_id, at FROM v_row_changes WHERE tbl = ? ORDER BY at DESC, id DESC LIMIT 1`, table).
		Scan(&by, &rid, &at)
	if err != nil {
		return a, obs.E(obs.Internal, "read latest row change", err)
	}
	a.LastBy, a.LastCallID = by.String, rid.String
	if a.LastAt, err = ParseTime(at); err != nil {
		return a, err
	}
	err = conn.QueryRowContext(ctx,
		`SELECT count(*), group_concat(DISTINCT op) FROM v_row_changes
		 WHERE tbl = ? AND at = ? AND coalesce(principal_id, '') = ? AND coalesce(request_id, '') = ?`,
		table, at, by.String, rid.String).Scan(&a.LastRows, &a.LastOps)
	if err != nil {
		return a, obs.E(obs.Internal, "count latest row changes", err)
	}
	return a, nil
}

// Changer is one principal's recent changes to a table.
type Changer struct {
	PrincipalID string
	At          time.Time // the latest
	Rows        int
}

// RecentChangers are the principals other than exclude who changed rows of
// the table at or after since, latest first.
func RecentChangers(ctx context.Context, conn *sql.Conn, table, exclude string, since time.Time) ([]Changer, error) {
	rows, err := conn.QueryContext(ctx,
		`SELECT principal_id, max(at), count(*) FROM v_row_changes
		 WHERE tbl = ? AND at >= ? AND principal_id IS NOT NULL AND principal_id <> ?
		 GROUP BY principal_id ORDER BY max(at) DESC LIMIT 3`, table, FormatTime(since), exclude)
	if err != nil {
		return nil, obs.E(obs.Internal, "list recent changers", err)
	}
	defer rows.Close()
	var out []Changer
	for rows.Next() {
		var c Changer
		var at string
		if err := rows.Scan(&c.PrincipalID, &at, &c.Rows); err != nil {
			return nil, obs.E(obs.Internal, "read recent changer", err)
		}
		if c.At, err = ParseTime(at); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		return nil, obs.E(obs.Internal, "list recent changers", err)
	}
	return out, nil
}

// RowChangesOfCall returns the rows recorded for one call, in order.
func RowChangesOfCall(ctx context.Context, conn *sql.Conn, principalID, requestID string) ([]RowChange, error) {
	rows, err := conn.QueryContext(ctx,
		`SELECT tbl, op, row_key, coalesce(old_values, ''), coalesce(new_values, ''), coalesce(principal_id, ''),
		        coalesce(request_id, ''), stmt, at
		 FROM v_row_changes WHERE principal_id = ? AND request_id = ? ORDER BY id`, principalID, requestID)
	if err != nil {
		return nil, obs.E(obs.Internal, "list row changes of a call", err)
	}
	defer rows.Close()
	var out []RowChange
	for rows.Next() {
		var c RowChange
		var at string
		if err := rows.Scan(&c.Table, &c.Op, &c.Key, &c.Old, &c.New, &c.PrincipalID, &c.RequestID, &c.Stmt, &at); err != nil {
			return nil, obs.E(obs.Internal, "read row change", err)
		}
		if c.At, err = ParseTime(at); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		return nil, obs.E(obs.Internal, "list row changes of a call", err)
	}
	return out, nil
}
