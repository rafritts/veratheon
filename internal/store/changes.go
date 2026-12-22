package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

// Change is one row of v_sql_writes as history and undo read it: one call
// through record that changed something, named by its id.
type Change struct {
	ID          int64
	Kind        string
	PrincipalID string
	RequestID   string
	At          time.Time
	Statement   string
	Writes      []string
	Shapes      []string
	RowsChanged int
	Undoes      int64
	Why         string // the reason the call carried; "" when none
}

const changeCols = `id, kind, coalesce(principal_id, ''), coalesce(request_id, ''), at, statement, writes, shapes, rows_changed, coalesce(undoes, 0), coalesce(why, '')`

func scanChange(row interface{ Scan(...any) error }) (Change, error) {
	var c Change
	var at, writes, shapes string
	if err := row.Scan(&c.ID, &c.Kind, &c.PrincipalID, &c.RequestID, &at, &c.Statement, &writes, &shapes, &c.RowsChanged, &c.Undoes, &c.Why); err != nil {
		return Change{}, err
	}
	_ = json.Unmarshal([]byte(writes), &c.Writes)
	_ = json.Unmarshal([]byte(shapes), &c.Shapes)
	var err error
	c.At, err = ParseTime(at)
	return c, err
}

// ChangeByID returns one change; found is false when there is none.
func ChangeByID(ctx context.Context, conn *sql.Conn, id int64) (Change, bool, error) {
	c, err := scanChange(conn.QueryRowContext(ctx, `SELECT `+changeCols+` FROM v_sql_writes WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Change{}, false, nil
	}
	if err != nil {
		return Change{}, false, obs.E(obs.Internal, "read a change", err)
	}
	return c, true, nil
}

// LastChangeTo is the latest change that wrote to the table or changed its
// shape, by principalID, or by anyone when principalID is "".
func LastChangeTo(ctx context.Context, conn *sql.Conn, table, principalID string) (Change, bool, error) {
	c, err := scanChange(conn.QueryRowContext(ctx, `SELECT `+changeCols+` FROM v_sql_writes w
		WHERE (? = '' OR principal_id = ?)
		  AND (EXISTS (SELECT 1 FROM json_each(w.writes) WHERE value = ?)
		       OR EXISTS (SELECT 1 FROM v_row_changes r WHERE r.change_id = w.id AND r.tbl = ?)
		       OR EXISTS (SELECT 1 FROM v_schema_changes s WHERE s.change_id = w.id AND (s.tbl = ? OR s.renamed_to = ?)))
		ORDER BY id DESC LIMIT 1`, principalID, principalID, table, table, table, table))
	if errors.Is(err, sql.ErrNoRows) {
		return Change{}, false, nil
	}
	if err != nil {
		return Change{}, false, obs.E(obs.Internal, "find the last change to a table", err)
	}
	return c, true, nil
}

const rowChangeCols = `id, tbl, op, row_key, coalesce(old_values, ''), coalesce(new_values, ''), coalesce(principal_id, ''),
	coalesce(request_id, ''), stmt, at, coalesce(change_id, 0),
	coalesce((SELECT w.why FROM v_sql_writes w WHERE w.id = v_row_changes.change_id), '')`

func scanRowChanges(rows *sql.Rows) ([]RowChange, error) {
	defer rows.Close()
	var out []RowChange
	for rows.Next() {
		var c RowChange
		var at string
		if err := rows.Scan(&c.ID, &c.Table, &c.Op, &c.Key, &c.Old, &c.New, &c.PrincipalID, &c.RequestID, &c.Stmt, &at, &c.ChangeID, &c.Why); err != nil {
			return nil, obs.E(obs.Internal, "read a row change", err)
		}
		var err error
		if c.At, err = ParseTime(at); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		return nil, obs.E(obs.Internal, "list row changes", err)
	}
	return out, nil
}

// RowChangesOfChange returns every row a change changed, in order.
func RowChangesOfChange(ctx context.Context, conn *sql.Conn, changeID int64) ([]RowChange, error) {
	rows, err := conn.QueryContext(ctx, `SELECT `+rowChangeCols+` FROM v_row_changes WHERE change_id = ? ORDER BY id`, changeID)
	if err != nil {
		return nil, obs.E(obs.Internal, "list the rows of a change", err)
	}
	return scanRowChanges(rows)
}

// RowChangesAfter returns the changes to a table recorded after the row
// change afterID, oldest first, at most limit; with keys set, only those
// whose key is one of them.
func RowChangesAfter(ctx context.Context, conn *sql.Conn, table string, afterID int64, keys []string, limit int) ([]RowChange, error) {
	q := `SELECT ` + rowChangeCols + ` FROM v_row_changes WHERE tbl = ? AND id > ?`
	args := []any{table, afterID}
	if len(keys) > 0 {
		q += ` AND row_key IN (?` + strings.Repeat(", ?", len(keys)-1) + `)`
		for _, k := range keys {
			args = append(args, k)
		}
	}
	rows, err := conn.QueryContext(ctx, q+` ORDER BY id LIMIT ?`, append(args, limit)...)
	if err != nil {
		return nil, obs.E(obs.Internal, "list later row changes", err)
	}
	return scanRowChanges(rows)
}

// RowChangesSince returns the changes to a table recorded after at, newest
// first, at most limit.
func RowChangesSince(ctx context.Context, conn *sql.Conn, table string, at time.Time, limit int) ([]RowChange, error) {
	rows, err := conn.QueryContext(ctx, `SELECT `+rowChangeCols+` FROM v_row_changes WHERE tbl = ? AND at > ?
		ORDER BY id DESC LIMIT ?`, table, FormatTime(at), limit)
	if err != nil {
		return nil, obs.E(obs.Internal, "list row changes since a time", err)
	}
	return scanRowChanges(rows)
}

// CountRowChangesSince counts the changes to a table recorded after at.
func CountRowChangesSince(ctx context.Context, conn *sql.Conn, table string, at time.Time) (int, error) {
	var n int
	err := conn.QueryRowContext(ctx, `SELECT count(*) FROM v_row_changes WHERE tbl = ? AND at > ?`, table, FormatTime(at)).Scan(&n)
	if err != nil {
		return 0, obs.E(obs.Internal, "count row changes since a time", err)
	}
	return n, nil
}

// HistoryFilter narrows a table's history.
type HistoryFilter struct {
	Since time.Time // after this; zero for all
	By    string    // a principal id; "" for anyone
}

func (f HistoryFilter) clause(args []any, prefix string) (string, []any) {
	q := ""
	if !f.Since.IsZero() {
		q += ` AND ` + prefix + `at > ?`
		args = append(args, FormatTime(f.Since))
	}
	if f.By != "" {
		q += ` AND ` + prefix + `principal_id = ?`
		args = append(args, f.By)
	}
	return q, args
}

// ChangeSummary is what one change did to the rows of one table.
type ChangeSummary struct {
	Change
	Inserted, Updated, Deleted int
}

// TableChanges returns the changes that touched rows of a table, newest
// first, from offset, at most limit, and how many there are in all.
func TableChanges(ctx context.Context, conn *sql.Conn, table string, f HistoryFilter, offset, limit int) ([]ChangeSummary, int, error) {
	where, args := f.clause([]any{table}, "")
	var total int
	if err := conn.QueryRowContext(ctx, `SELECT count(DISTINCT coalesce(change_id, -id)) FROM v_row_changes WHERE tbl = ?`+where, args...).Scan(&total); err != nil {
		return nil, 0, obs.E(obs.Internal, "count a table's changes", err)
	}
	rwhere, _ := f.clause(nil, "r.")
	rows, err := conn.QueryContext(ctx, `SELECT coalesce(r.change_id, 0), coalesce(w.kind, 'sql'), coalesce(r.principal_id, ''), coalesce(r.request_id, ''),
		       max(r.at), coalesce(w.statement, ''), coalesce(w.undoes, 0), coalesce(w.why, ''),
		       sum(r.op = 'insert'), sum(r.op = 'update'), sum(r.op = 'delete')
		FROM v_row_changes r LEFT JOIN v_sql_writes w ON w.id = r.change_id
		WHERE r.tbl = ?`+rwhere+`
		GROUP BY coalesce(r.change_id, -r.id) ORDER BY max(r.id) DESC LIMIT ? OFFSET ?`, append(args, limit, offset)...)
	if err != nil {
		return nil, 0, obs.E(obs.Internal, "list a table's changes", err)
	}
	defer rows.Close()
	var out []ChangeSummary
	for rows.Next() {
		var c ChangeSummary
		var at string
		if err := rows.Scan(&c.ID, &c.Kind, &c.PrincipalID, &c.RequestID, &at, &c.Statement, &c.Undoes, &c.Why, &c.Inserted, &c.Updated, &c.Deleted); err != nil {
			return nil, 0, obs.E(obs.Internal, "read a table's change", err)
		}
		if c.At, err = ParseTime(at); err != nil {
			return nil, 0, err
		}
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, obs.E(obs.Internal, "list a table's changes", err)
	}
	return out, total, nil
}

// TableShapeChanges returns the changes of shape to a table, under its name
// or as the target of a rename, newest first, from offset, at most limit,
// and how many there are in all.
func TableShapeChanges(ctx context.Context, conn *sql.Conn, table string, f HistoryFilter, offset, limit int) ([]SchemaChange, int, error) {
	where, args := f.clause([]any{table, table}, "")
	var total int
	if err := conn.QueryRowContext(ctx, `SELECT count(*) FROM v_schema_changes WHERE (tbl = ? OR renamed_to = ?)`+where, args...).Scan(&total); err != nil {
		return nil, 0, obs.E(obs.Internal, "count a table's changes of shape", err)
	}
	rows, err := conn.QueryContext(ctx,
		`SELECT tbl, kind, renamed_to, coalesce(shape_before, ''), coalesce(shape_after, ''), marked_copy,
		        coalesce(principal_id, ''), coalesce(request_id, ''), at, coalesce(change_id, 0)
		 FROM v_schema_changes WHERE (tbl = ? OR renamed_to = ?)`+where+` ORDER BY at DESC, id DESC LIMIT ? OFFSET ?`,
		append(args, limit, offset)...)
	if err != nil {
		return nil, 0, obs.E(obs.Internal, "list a table's changes of shape", err)
	}
	defer rows.Close()
	var out []SchemaChange
	for rows.Next() {
		var c SchemaChange
		var at string
		if err := rows.Scan(&c.Table, &c.Kind, &c.RenamedTo, &c.Before, &c.After, &c.MarkedCopy,
			&c.PrincipalID, &c.RequestID, &at, &c.ChangeID); err != nil {
			return nil, 0, obs.E(obs.Internal, "read a change of shape", err)
		}
		if c.At, err = ParseTime(at); err != nil {
			return nil, 0, err
		}
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, obs.E(obs.Internal, "list a table's changes of shape", err)
	}
	return out, total, nil
}

// ShapeChangesSince returns the changes of shape to a table after at,
// oldest first.
func ShapeChangesSince(ctx context.Context, conn *sql.Conn, table string, at time.Time) ([]SchemaChange, error) {
	out, _, err := TableShapeChanges(ctx, conn, table, HistoryFilter{Since: at}, 0, 1000)
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out, err
}

// LastDrop is the latest drop of a table of this name; found is false when
// none is recorded.
func LastDrop(ctx context.Context, conn *sql.Conn, table string) (SchemaChange, bool, error) {
	all, _, err := TableShapeChanges(ctx, conn, table, HistoryFilter{}, 0, 1000)
	if err != nil {
		return SchemaChange{}, false, err
	}
	for _, c := range all {
		if c.Kind == "drop_table" && c.Table == table {
			return c, true, nil
		}
	}
	return SchemaChange{}, false, nil
}

// RowKeyHistory returns the changes to one row of a table, newest first,
// from offset, at most limit, and how many there are. A change matches
// when its key is one of keys, or when it is an update whose new values
// give the row one of keys: newKey reads that from the new values.
func RowKeyHistory(ctx context.Context, conn *sql.Conn, table string, keys []string, newKey string, f HistoryFilter, offset, limit int) ([]RowChange, int, error) {
	if len(keys) == 0 {
		return nil, 0, nil
	}
	in := `(?` + strings.Repeat(", ?", len(keys)-1) + `)`
	match := `tbl = ? AND (row_key IN ` + in
	args := []any{table}
	for _, k := range keys {
		args = append(args, k)
	}
	if newKey != "" {
		match += ` OR (op = 'update' AND ` + newKey + ` IN ` + in + `)`
		for _, k := range keys {
			args = append(args, k)
		}
	}
	match += `)`
	where, args := f.clause(args, "")
	var total int
	if err := conn.QueryRowContext(ctx, `SELECT count(*) FROM v_row_changes WHERE `+match+where, args...).Scan(&total); err != nil {
		return nil, 0, obs.E(obs.Internal, "count a row's changes", err)
	}
	rows, err := conn.QueryContext(ctx, `SELECT `+rowChangeCols+` FROM v_row_changes WHERE `+match+where+
		` ORDER BY id DESC LIMIT ? OFFSET ?`, append(args, limit, offset)...)
	if err != nil {
		return nil, 0, obs.E(obs.Internal, "list a row's changes", err)
	}
	out, err := scanRowChanges(rows)
	return out, total, err
}

// TableHistoryOn reports whether row history is kept for a table. It is
// on unless the librarian turned it off.
func TableHistoryOn(ctx context.Context, conn *sql.Conn, table string) (bool, error) {
	var on int
	err := conn.QueryRowContext(ctx, `SELECT history FROM v_tables WHERE name = ?`, table).Scan(&on)
	if errors.Is(err, sql.ErrNoRows) {
		return true, nil
	}
	if err != nil {
		return false, obs.E(obs.Internal, "read a table's history setting", err)
	}
	return on == 1, nil
}

// SetTableHistory turns a table's row history on or off, recording the
// table if it was made outside a verb.
func SetTableHistory(ctx context.Context, conn *sql.Conn, table, area string, on bool, now time.Time) error {
	v := 0
	if on {
		v = 1
	}
	_, err := conn.ExecContext(ctx,
		`INSERT INTO v_tables (name, area, created_at, history) VALUES (?, ?, ?, ?)
		 ON CONFLICT (name) DO UPDATE SET history = excluded.history`, table, area, FormatTime(now), v)
	if err != nil {
		return obs.E(obs.Internal, "set a table's history", err)
	}
	return nil
}

// Export is one row of v_exports.
type Export struct {
	PrincipalID string
	RequestID   string
	At          time.Time
	Statement   string
	Reads       []string
	Format      string
	Rows        int64
	Bytes       int64
	BlobKey     string
}

// InsertExport records an export.
func InsertExport(ctx context.Context, conn *sql.Conn, e Export) error {
	reads := e.Reads
	if reads == nil {
		reads = []string{}
	}
	b, _ := json.Marshal(reads)
	_, err := conn.ExecContext(ctx,
		`INSERT INTO v_exports (principal_id, request_id, at, statement, reads, format, rows, bytes, blob_key)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		nullString(e.PrincipalID), nullString(e.RequestID), FormatTime(e.At), e.Statement, string(b), e.Format, e.Rows, e.Bytes, e.BlobKey)
	if err != nil {
		return obs.E(obs.Internal, "insert export", err)
	}
	return nil
}

func nullID(n int64) any {
	if n == 0 {
		return nil
	}
	return n
}

// ShapeChangesOfChange returns the changes of shape one change made, in
// order.
func ShapeChangesOfChange(ctx context.Context, conn *sql.Conn, changeID int64) ([]SchemaChange, error) {
	rows, err := conn.QueryContext(ctx,
		`SELECT tbl, kind, renamed_to, coalesce(shape_before, ''), coalesce(shape_after, ''), marked_copy,
		        coalesce(principal_id, ''), coalesce(request_id, ''), at, coalesce(change_id, 0)
		 FROM v_schema_changes WHERE change_id = ? ORDER BY id`, changeID)
	if err != nil {
		return nil, obs.E(obs.Internal, "list the changes of shape of a change", err)
	}
	defer rows.Close()
	var out []SchemaChange
	for rows.Next() {
		var c SchemaChange
		var at string
		if err := rows.Scan(&c.Table, &c.Kind, &c.RenamedTo, &c.Before, &c.After, &c.MarkedCopy,
			&c.PrincipalID, &c.RequestID, &at, &c.ChangeID); err != nil {
			return nil, obs.E(obs.Internal, "read a change of shape", err)
		}
		if c.At, err = ParseTime(at); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		return nil, obs.E(obs.Internal, "list the changes of shape of a change", err)
	}
	return out, nil
}

// ChangedSince reports whether anything changed the table, its rows or its
// shape, in a change after changeID.
func ChangedSince(ctx context.Context, conn *sql.Conn, table string, changeID int64) (bool, error) {
	var n int
	err := conn.QueryRowContext(ctx, `SELECT
		(SELECT count(*) FROM v_row_changes WHERE tbl = ? AND coalesce(change_id, 0) > ?) +
		(SELECT count(*) FROM v_schema_changes WHERE (tbl = ? OR renamed_to = ?) AND coalesce(change_id, 0) > ?)`,
		table, changeID, table, table, changeID).Scan(&n)
	if err != nil {
		return false, obs.E(obs.Internal, "look for later changes to a table", err)
	}
	return n > 0, nil
}

// HistoryBytesOfChange is the size of the row history a change recorded:
// what reading it back holds.
func HistoryBytesOfChange(ctx context.Context, conn *sql.Conn, changeID int64) (int64, error) {
	var n int64
	err := conn.QueryRowContext(ctx, `SELECT coalesce(sum(length(row_key) + coalesce(length(old_values), 0) + coalesce(length(new_values), 0)), 0)
		FROM v_row_changes WHERE change_id = ?`, changeID).Scan(&n)
	if err != nil {
		return 0, obs.E(obs.Internal, "size the rows of a change", err)
	}
	return n, nil
}

// HistoryBytesSince is the size of the newest limit row changes to a table
// after at: what RowChangesSince reads back.
func HistoryBytesSince(ctx context.Context, conn *sql.Conn, table string, at time.Time, limit int) (int64, error) {
	var n int64
	err := conn.QueryRowContext(ctx, `SELECT coalesce(sum(n), 0) FROM (SELECT length(row_key) + coalesce(length(old_values), 0) + coalesce(length(new_values), 0) AS n
		FROM v_row_changes WHERE tbl = ? AND at > ? ORDER BY id DESC LIMIT ?)`, table, FormatTime(at), limit).Scan(&n)
	if err != nil {
		return 0, obs.E(obs.Internal, "size the row changes of a table", err)
	}
	return n, nil
}
