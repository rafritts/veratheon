package store

import (
	"context"
	"database/sql"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

// Link is one row of v_links: From was made from To. Kinds and keys are as
// the table's comments say.
type Link struct {
	ID          int64
	FromKind    string
	FromKey     string
	FromVersion int
	ToKind      string
	ToKey       string
	DeclaredBy  string
	DeclaredAt  time.Time
}

const linkCols = `id, from_kind, from_key, from_version, to_kind, to_key, declared_by, declared_at`

// InsertLink stores one link and reports whether it is new: the same
// source declared twice is stored once.
func InsertLink(ctx context.Context, conn *sql.Conn, l Link) (bool, error) {
	res, err := conn.ExecContext(ctx,
		`INSERT INTO v_links (from_kind, from_key, from_version, to_kind, to_key, declared_by, declared_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?) ON CONFLICT DO NOTHING`,
		l.FromKind, l.FromKey, l.FromVersion, l.ToKind, l.ToKey, nullString(l.DeclaredBy), FormatTime(l.DeclaredAt))
	if err != nil {
		return false, obs.E(obs.Internal, "insert link", err)
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// LinkExists reports whether that link is already stored.
func LinkExists(ctx context.Context, conn *sql.Conn, fromKind, fromKey, toKind, toKey string) (bool, error) {
	var n int
	err := conn.QueryRowContext(ctx,
		`SELECT count(*) FROM v_links WHERE from_kind = ? AND from_key = ? AND to_kind = ? AND to_key = ?`,
		fromKind, fromKey, toKind, toKey).Scan(&n)
	if err != nil {
		return false, obs.E(obs.Internal, "look for a link", err)
	}
	return n > 0, nil
}

// CountLinksFrom counts the sources declared for an item.
func CountLinksFrom(ctx context.Context, conn *sql.Conn, kind, key string) (int, error) {
	var n int
	err := conn.QueryRowContext(ctx, `SELECT count(*) FROM v_links WHERE from_kind = ? AND from_key = ?`, kind, key).Scan(&n)
	if err != nil {
		return 0, obs.E(obs.Internal, "count links", err)
	}
	return n, nil
}

// LinksFrom returns what an item was made from, oldest first, at most
// limit, and how many there are in all.
func LinksFrom(ctx context.Context, conn *sql.Conn, kind, key string, limit int) ([]Link, int, error) {
	return links(ctx, conn, `from_kind = ? AND from_key = ?`, kind, key, limit)
}

// LinksTo returns what was made from a thing, oldest first, at most limit,
// and how many there are in all.
func LinksTo(ctx context.Context, conn *sql.Conn, kind, key string, limit int) ([]Link, int, error) {
	return links(ctx, conn, `to_kind = ? AND to_key = ?`, kind, key, limit)
}

func links(ctx context.Context, conn *sql.Conn, where, kind, key string, limit int) ([]Link, int, error) {
	var total int
	if err := conn.QueryRowContext(ctx, `SELECT count(*) FROM v_links WHERE `+where, kind, key).Scan(&total); err != nil {
		return nil, 0, obs.E(obs.Internal, "count links", err)
	}
	rows, err := conn.QueryContext(ctx, `SELECT `+linkCols+` FROM v_links WHERE `+where+` ORDER BY id LIMIT ?`, kind, key, limit)
	if err != nil {
		return nil, 0, obs.E(obs.Internal, "list links", err)
	}
	defer rows.Close()
	var out []Link
	for rows.Next() {
		var l Link
		var by sql.NullString
		var at string
		if err := rows.Scan(&l.ID, &l.FromKind, &l.FromKey, &l.FromVersion, &l.ToKind, &l.ToKey, &by, &at); err != nil {
			return nil, 0, obs.E(obs.Internal, "read link", err)
		}
		l.DeclaredBy = by.String
		if l.DeclaredAt, err = ParseTime(at); err != nil {
			return nil, 0, err
		}
		out = append(out, l)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, obs.E(obs.Internal, "list links", err)
	}
	return out, total, nil
}

// NotePathByID returns where a note is, or was when it was removed.
func NotePathByID(ctx context.Context, conn *sql.Conn, id int64) (path string, removed bool, err error) {
	var r int
	err = conn.QueryRowContext(ctx, `SELECT path, removed FROM v_notes WHERE id = ?`, id).Scan(&path, &r)
	if err != nil {
		return "", false, notFound(err, "read note path")
	}
	return path, r == 1, nil
}
