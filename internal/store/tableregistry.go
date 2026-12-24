package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/rafritts/veratheon/internal/obs"
)

// TableRecord is one row of v_tables: a bot-made table's area, description
// and maker.
type TableRecord struct {
	Name        string
	Area        string // "" when no area's prefix covers the name
	Description string
	CreatedBy   string
	CreatedAt   time.Time
}

// RegisterTable records a new table. A table of that name recorded earlier
// (dropped outside a verb, say) is replaced: the table that exists now is
// the one that counts.
func RegisterTable(ctx context.Context, conn *sql.Conn, t TableRecord) error {
	_, err := conn.ExecContext(ctx,
		`INSERT INTO v_tables (name, area, description, created_by, created_at) VALUES (?, ?, ?, ?, ?)
		 ON CONFLICT (name) DO UPDATE SET area = excluded.area, description = excluded.description,
		   created_by = excluded.created_by, created_at = excluded.created_at`,
		t.Name, t.Area, t.Description, nullString(t.CreatedBy), FormatTime(t.CreatedAt))
	if err != nil {
		return obs.E(obs.Internal, "register table", err)
	}
	return nil
}

// ForgetTable removes a dropped table's record.
func ForgetTable(ctx context.Context, conn *sql.Conn, name string) error {
	if _, err := conn.ExecContext(ctx, `DELETE FROM v_tables WHERE name = ?`, name); err != nil {
		return obs.E(obs.Internal, "forget table", err)
	}
	return nil
}

// RenameTable carries a table's record and history to its new name, and
// everything else that names it: lineage, handles, stored references (the
// table's and its rows') and comment threads. area is the area the new
// name falls under.
func RenameTable(ctx context.Context, conn *sql.Conn, from, to, area string) error {
	for _, s := range []struct {
		q    string
		args []any
	}{
		{`UPDATE v_tables SET name = ?, area = ? WHERE name = ?`, []any{to, area, from}},
		{`UPDATE v_row_changes SET tbl = ? WHERE tbl = ?`, []any{to, from}},
		{`UPDATE v_schema_changes SET tbl = ? WHERE tbl = ?`, []any{to, from}},
	} {
		if _, err := conn.ExecContext(ctx, s.q, s.args...); err != nil {
			return obs.E(obs.Internal, "rename table record", err)
		}
	}
	return renameTableLinks(ctx, conn, from, to)
}

// renameTableLinks moves what refers to a table, or to one of its rows
// ("from/42"), to the new name.
func renameTableLinks(ctx context.Context, conn *sql.Conn, from, to string) error {
	row := `? || substr(%s, ?)`
	n := len([]rune(from)) + 1 // where "/42" starts in "from/42", in characters
	for _, s := range []struct {
		q    string
		args []any
	}{
		{`UPDATE v_links SET from_key = ? WHERE from_kind = 'table' AND from_key = ?`, []any{to, from}},
		{`UPDATE OR IGNORE v_links SET to_key = ? WHERE to_kind = 'table' AND to_key = ?`, []any{to, from}},
		{`UPDATE OR IGNORE v_links SET to_key = ` + fmt.Sprintf(row, "to_key") + ` WHERE to_kind = 'row' AND instr(to_key, ?) = 1`, []any{to, n, from + "/"}},
		// What OR IGNORE left is a link the item already has under the new name.
		{`DELETE FROM v_links WHERE (to_kind = 'table' AND to_key = ?) OR (to_kind = 'row' AND instr(to_key, ?) = 1)`, []any{from, from + "/"}},
		{`UPDATE v_handles SET target = ? WHERE kind IN ('table', 'row') AND target = ?`, []any{to, from}},
		{`UPDATE v_refs SET to_key = ? WHERE to_kind = 'table' AND to_key = ?`, []any{to, from}},
		{`UPDATE v_refs SET to_key = ` + fmt.Sprintf(row, "to_key") + ` WHERE to_kind = 'row' AND instr(to_key, ?) = 1`, []any{to, n, from + "/"}},
		{`UPDATE v_comment_threads SET anchor = ? WHERE anchor_kind = 'table' AND anchor = ?`, []any{to, from}},
		{`UPDATE v_comment_threads SET anchor = ` + fmt.Sprintf(row, "anchor") + ` WHERE anchor_kind = 'row' AND instr(anchor, ?) = 1`, []any{to, n, from + "/"}},
	} {
		if _, err := conn.ExecContext(ctx, s.q, s.args...); err != nil {
			return obs.E(obs.Internal, "move what refers to a renamed table", err)
		}
	}
	return nil
}

// SetTableDescription sets a table's description, recording the table if
// it had no record (one made before records were kept).
func SetTableDescription(ctx context.Context, conn *sql.Conn, name, area, description string, now time.Time) error {
	_, err := conn.ExecContext(ctx,
		`INSERT INTO v_tables (name, area, description, created_at) VALUES (?, ?, ?, ?)
		 ON CONFLICT (name) DO UPDATE SET description = excluded.description`,
		name, area, description, FormatTime(now))
	if err != nil {
		return obs.E(obs.Internal, "set table description", err)
	}
	return nil
}

// TableRecordByName returns the record; found is false when there is none.
func TableRecordByName(ctx context.Context, conn *sql.Conn, name string) (TableRecord, bool, error) {
	var t TableRecord
	var by sql.NullString
	var at string
	err := conn.QueryRowContext(ctx,
		`SELECT name, area, description, created_by, created_at FROM v_tables WHERE name = ?`, name).
		Scan(&t.Name, &t.Area, &t.Description, &by, &at)
	if errors.Is(err, sql.ErrNoRows) {
		return TableRecord{}, false, nil
	}
	if err != nil {
		return TableRecord{}, false, obs.E(obs.Internal, "read table record", err)
	}
	t.CreatedBy = by.String
	t.CreatedAt, err = ParseTime(at)
	return t, err == nil, err
}

// BotTables returns the names of every bot-made table and view in the
// file, by name. Veratheon's own tables and SQLite's are never among them.
func BotTables(ctx context.Context, conn *sql.Conn) ([]string, error) {
	rows, err := conn.QueryContext(ctx,
		`SELECT name FROM sqlite_schema WHERE type IN ('table', 'view')
		 AND name NOT LIKE 'v\_%' ESCAPE '\' AND name NOT LIKE 'sqlite\_%' ESCAPE '\' ORDER BY name`)
	if err != nil {
		return nil, obs.E(obs.Internal, "list bot tables", err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			return nil, obs.E(obs.Internal, "read bot table name", err)
		}
		out = append(out, n)
	}
	if err := rows.Err(); err != nil {
		return nil, obs.E(obs.Internal, "list bot tables", err)
	}
	return out, nil
}

// TableExists reports whether a workspace table or view of that name is in
// the file. Veratheon's own tables and SQLite's are never user tables.
func TableExists(ctx context.Context, conn *sql.Conn, name string) (bool, error) {
	var n int
	err := conn.QueryRowContext(ctx,
		`SELECT count(*) FROM sqlite_schema WHERE type IN ('table', 'view') AND name = ?
		 AND name NOT LIKE 'v\_%' ESCAPE '\' AND name NOT LIKE 'sqlite\_%' ESCAPE '\'`, name).Scan(&n)
	if err != nil {
		return false, obs.E(obs.Internal, "look for a table", err)
	}
	return n > 0, nil
}
