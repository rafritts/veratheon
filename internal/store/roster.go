package store

import (
	"context"
	"database/sql"

	"github.com/rafritts/veratheon/internal/obs"
)

// Principals returns every principal in the file, oldest first.
func Principals(ctx context.Context, conn *sql.Conn) ([]Principal, error) {
	rows, err := conn.QueryContext(ctx, `SELECT `+principalCols+` FROM v_principals ORDER BY created_at, name`)
	if err != nil {
		return nil, obs.E(obs.Internal, "list principals", err)
	}
	defer rows.Close()
	var out []Principal
	for rows.Next() {
		p, err := scanPrincipal(rows)
		if err != nil {
			return nil, obs.E(obs.Internal, "read principal", err)
		}
		out = append(out, p)
	}
	if err := rows.Err(); err != nil {
		return nil, obs.E(obs.Internal, "list principals", err)
	}
	return out, nil
}

// NoteTitle is a live note's path and title, without its body.
type NoteTitle struct {
	Path  string
	Title string
}

// NotesUnder returns up to limit live notes under a folder, by path, and
// how many there are in all.
func NotesUnder(ctx context.Context, conn *sql.Conn, folder string, limit int) ([]NoteTitle, int, error) {
	var total int
	like := escapeLike(folder) + "%"
	if err := conn.QueryRowContext(ctx,
		`SELECT count(*) FROM v_notes WHERE removed = 0 AND path LIKE ? ESCAPE '\'`, like).Scan(&total); err != nil {
		return nil, 0, obs.E(obs.Internal, "count notes under a folder", err)
	}
	rows, err := conn.QueryContext(ctx,
		`SELECT path, title FROM v_notes WHERE removed = 0 AND path LIKE ? ESCAPE '\' ORDER BY path LIMIT ?`, like, limit)
	if err != nil {
		return nil, 0, obs.E(obs.Internal, "list notes under a folder", err)
	}
	defer rows.Close()
	var out []NoteTitle
	for rows.Next() {
		var n NoteTitle
		if err := rows.Scan(&n.Path, &n.Title); err != nil {
			return nil, 0, obs.E(obs.Internal, "read note title", err)
		}
		out = append(out, n)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, obs.E(obs.Internal, "list notes under a folder", err)
	}
	return out, total, nil
}

func escapeLike(s string) string {
	var b []byte
	for i := 0; i < len(s); i++ {
		if s[i] == '%' || s[i] == '_' || s[i] == '\\' {
			b = append(b, '\\')
		}
		b = append(b, s[i])
	}
	return string(b)
}
