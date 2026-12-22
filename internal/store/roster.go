package store

import (
	"context"
	"database/sql"
	"errors"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

// Principals returns every principal, oldest first. A workspace has dozens,
// not thousands.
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

// HolderOfRank returns the active principal of a rank held by one bot at a
// time (the Chief of Staff, the librarian); found is false when there is
// none.
func HolderOfRank(ctx context.Context, conn *sql.Conn, r Rank) (p Principal, found bool, err error) {
	p, err = scanPrincipal(conn.QueryRowContext(ctx,
		`SELECT `+principalCols+` FROM v_principals WHERE rank = ? AND state = 'active' ORDER BY created_at LIMIT 1`, string(r)))
	if errors.Is(err, sql.ErrNoRows) {
		return Principal{}, false, nil
	}
	if err != nil {
		return Principal{}, false, obs.E(obs.Internal, "find holder of rank", err)
	}
	return p, true, nil
}

// ActiveCredential returns the principal's current PAT row; found is false
// when it has none (a human, or every PAT replaced).
func ActiveCredential(ctx context.Context, conn *sql.Conn, principalID string) (c Credential, found bool, err error) {
	var hash string
	err = conn.QueryRowContext(ctx,
		`SELECT hash FROM v_credentials WHERE principal_id = ? AND state = 'active' ORDER BY created_at DESC LIMIT 1`,
		principalID).Scan(&hash)
	if errors.Is(err, sql.ErrNoRows) {
		return Credential{}, false, nil
	}
	if err != nil {
		return Credential{}, false, obs.E(obs.Internal, "find active credential", err)
	}
	c, err = CredentialByHash(ctx, conn, hash)
	return c, err == nil, err
}

// HasGroup reports whether a group exists.
func HasGroup(ctx context.Context, conn *sql.Conn, name string) (bool, error) {
	var n int
	if err := conn.QueryRowContext(ctx, `SELECT count(*) FROM v_groups WHERE name = ?`, name).Scan(&n); err != nil {
		return false, obs.E(obs.Internal, "check group", err)
	}
	return n > 0, nil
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
