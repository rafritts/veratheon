package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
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

// RegisterTable records a new table and makes its creator the custodian.
// A table of that name recorded earlier (dropped outside a verb, say) is
// replaced: the table that exists now is the one that counts.
func RegisterTable(ctx context.Context, conn *sql.Conn, t TableRecord) error {
	_, err := conn.ExecContext(ctx,
		`INSERT INTO v_tables (name, area, description, created_by, created_at) VALUES (?, ?, ?, ?, ?)
		 ON CONFLICT (name) DO UPDATE SET area = excluded.area, description = excluded.description,
		   created_by = excluded.created_by, created_at = excluded.created_at`,
		t.Name, t.Area, t.Description, nullString(t.CreatedBy), FormatTime(t.CreatedAt))
	if err != nil {
		return obs.E(obs.Internal, "register table", err)
	}
	return SetCustodian(ctx, conn, "table", t.Name, t.CreatedBy, t.CreatedAt)
}

// ForgetTable removes a dropped table's record and custody. Grants made on
// the table by name go too: a table made later under the same name is a
// different table and must not inherit them.
func ForgetTable(ctx context.Context, conn *sql.Conn, name string) error {
	for _, q := range []string{
		`DELETE FROM v_tables WHERE name = ?`,
		`DELETE FROM v_custody WHERE kind = 'table' AND target = ?`,
		`DELETE FROM v_grants WHERE on_kind = 'table' AND target = ?`,
	} {
		if _, err := conn.ExecContext(ctx, q, name); err != nil {
			return obs.E(obs.Internal, "forget table", err)
		}
	}
	return nil
}

// RenameTable carries a table's record, custody, Grants and history to its
// new name, and everything else that names it: lineage, handles, stored
// references (the table's and its rows') and comment threads. area is the
// area the new name falls under. Call it before recording the rename
// itself, which keeps the old name. The text of notes that refer to the
// old name is rewritten by note.RewriteTableReferences, which needs the
// reference parser.
func RenameTable(ctx context.Context, conn *sql.Conn, from, to, area string) error {
	for _, s := range []struct {
		q    string
		args []any
	}{
		{`UPDATE v_tables SET name = ?, area = ? WHERE name = ?`, []any{to, area, from}},
		{`UPDATE v_custody SET target = ? WHERE kind = 'table' AND target = ?`, []any{to, from}},
		{`UPDATE OR IGNORE v_grants SET target = ? WHERE on_kind = 'table' AND target = ?`, []any{to, from}},
		{`DELETE FROM v_grants WHERE on_kind = 'table' AND target = ?`, []any{from}},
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

// GrantHoldersOfTable names who holds a Grant that reaches the table: on
// the table itself, or on an area whose prefix covers it. Groups are
// written "group <name>"; bots by name. Sorted, without repeats.
func GrantHoldersOfTable(ctx context.Context, conn *sql.Conn, table string) ([]string, error) {
	rows, err := conn.QueryContext(ctx,
		`SELECT DISTINCT CASE WHEN g.group_name IS NOT NULL THEN 'group ' || g.group_name ELSE coalesce(p.name, g.principal_id) END AS who
		 FROM v_grants g
		 LEFT JOIN v_principals p ON p.id = g.principal_id
		 LEFT JOIN v_areas a ON g.on_kind = 'area' AND a.name = g.target
		 WHERE (g.on_kind = 'table' AND g.target = ?)
		    OR (g.on_kind = 'area' AND a.state = 'active' AND a.table_prefix IS NOT NULL AND substr(?, 1, length(a.table_prefix)) = a.table_prefix)
		 ORDER BY who`, table, table)
	if err != nil {
		return nil, obs.E(obs.Internal, "list Grant holders of a table", err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var w string
		if err := rows.Scan(&w); err != nil {
			return nil, obs.E(obs.Internal, "read Grant holder", err)
		}
		out = append(out, w)
	}
	if err := rows.Err(); err != nil {
		return nil, obs.E(obs.Internal, "list Grant holders of a table", err)
	}
	return out, nil
}

// TableReach is one Grant that reaches a table, and how: who holds it
// ("group sales" or a bot's name), its level, and what it is on.
type TableReach struct {
	Who, Level, OnKind, Target string
}

// GrantsReachingTable is every Grant that reaches the table: on the table
// itself, or on an area whose prefix covers it. The name need not exist
// yet, so a dry run can say who a new table would reach.
func GrantsReachingTable(ctx context.Context, conn *sql.Conn, table string) ([]TableReach, error) {
	rows, err := conn.QueryContext(ctx,
		`SELECT CASE WHEN g.group_name IS NOT NULL THEN 'group ' || g.group_name ELSE coalesce(p.name, g.principal_id) END AS who,
		        g.level, g.on_kind, g.target
		 FROM v_grants g
		 LEFT JOIN v_principals p ON p.id = g.principal_id
		 LEFT JOIN v_areas a ON g.on_kind = 'area' AND a.name = g.target
		 WHERE (g.on_kind = 'table' AND g.target = ?)
		    OR (g.on_kind = 'area' AND a.state = 'active' AND a.table_prefix IS NOT NULL AND substr(?, 1, length(a.table_prefix)) = a.table_prefix)
		 ORDER BY who, g.on_kind, g.level`, table, table)
	if err != nil {
		return nil, obs.E(obs.Internal, "list Grants reaching a table", err)
	}
	defer rows.Close()
	var out []TableReach
	for rows.Next() {
		var r TableReach
		if err := rows.Scan(&r.Who, &r.Level, &r.OnKind, &r.Target); err != nil {
			return nil, obs.E(obs.Internal, "read a Grant reaching a table", err)
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, obs.E(obs.Internal, "list Grants reaching a table", err)
	}
	return out, nil
}
