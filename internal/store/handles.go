package store

import (
	"context"
	"database/sql"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

// Handle is one row of v_handles: a name a bot gave to something it found.
type Handle struct {
	Name     string
	Kind     string // note, table, row
	Target   string // note id or table name
	RowID    string
	LineFrom int
	LineTo   int
	Version  int
	MadeBy   string
	MadeAt   time.Time
}

const handleCols = `name, kind, target, row_id, line_from, line_to, version, made_by, made_at`

func scanHandle(row interface{ Scan(...any) error }) (Handle, error) {
	var h Handle
	var at string
	if err := row.Scan(&h.Name, &h.Kind, &h.Target, &h.RowID, &h.LineFrom, &h.LineTo, &h.Version, &h.MadeBy, &at); err != nil {
		return Handle{}, err
	}
	var err error
	h.MadeAt, err = ParseTime(at)
	return h, err
}

// HandleByName returns the handle of that name, ignoring case, or
// obs.NotFound.
func HandleByName(ctx context.Context, conn *sql.Conn, name string) (Handle, error) {
	h, err := scanHandle(conn.QueryRowContext(ctx, `SELECT `+handleCols+` FROM v_handles WHERE name = ?`, name))
	if err != nil {
		return Handle{}, notFound(err, "read handle")
	}
	return h, nil
}

// HandleNames returns every handle's name, by name.
func HandleNames(ctx context.Context, conn *sql.Conn) ([]string, error) {
	rows, err := conn.QueryContext(ctx, `SELECT name FROM v_handles ORDER BY name`)
	if err != nil {
		return nil, obs.E(obs.Internal, "list handles", err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			return nil, obs.E(obs.Internal, "read handle name", err)
		}
		out = append(out, n)
	}
	if err := rows.Err(); err != nil {
		return nil, obs.E(obs.Internal, "list handles", err)
	}
	return out, nil
}

// HandlesOn returns the handles that name a note or a table, by name.
func HandlesOn(ctx context.Context, conn *sql.Conn, kind, target string) ([]Handle, error) {
	q := `SELECT ` + handleCols + ` FROM v_handles WHERE kind = ? AND target = ? ORDER BY name`
	args := []any{kind, target}
	if kind == "table" {
		q = `SELECT ` + handleCols + ` FROM v_handles WHERE kind IN ('table', 'row') AND target = ? ORDER BY name`
		args = []any{target}
	}
	rows, err := conn.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, obs.E(obs.Internal, "list handles on a target", err)
	}
	defer rows.Close()
	var out []Handle
	for rows.Next() {
		h, err := scanHandle(rows)
		if err != nil {
			return nil, obs.E(obs.Internal, "read handle", err)
		}
		out = append(out, h)
	}
	if err := rows.Err(); err != nil {
		return nil, obs.E(obs.Internal, "list handles on a target", err)
	}
	return out, nil
}

// InsertHandle stores a handle. One of the same name is obs.Conflict.
func InsertHandle(ctx context.Context, conn *sql.Conn, h Handle) error {
	_, err := conn.ExecContext(ctx,
		`INSERT INTO v_handles (`+handleCols+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		h.Name, h.Kind, h.Target, h.RowID, h.LineFrom, h.LineTo, h.Version, h.MadeBy, FormatTime(h.MadeAt))
	if err != nil {
		if isUnique(err) {
			return obs.E(obs.Conflict, "a handle of that name exists", nil)
		}
		return obs.E(obs.Internal, "insert handle", err)
	}
	return nil
}

// DeleteHandle removes a handle by name.
func DeleteHandle(ctx context.Context, conn *sql.Conn, name string) error {
	res, err := conn.ExecContext(ctx, `DELETE FROM v_handles WHERE name = ?`, name)
	if err != nil {
		return obs.E(obs.Internal, "delete handle", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return obs.E(obs.NotFound, "no handle of that name", nil)
	}
	return nil
}

// NoteInfoByID returns the live note with that id without its body, or
// obs.NotFound: what a handle or a link naming a note by id finds now.
func NoteInfoByID(ctx context.Context, conn *sql.Conn, id int64) (NoteInfo, error) {
	n, err := scanNoteInfo(conn.QueryRowContext(ctx,
		`SELECT `+noteInfoCols+` FROM v_notes WHERE id = ? AND removed = 0`, id))
	if err != nil {
		return NoteInfo{}, notFound(err, "read note info by id")
	}
	return n, nil
}
