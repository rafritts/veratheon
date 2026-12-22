package store

import (
	"context"
	"database/sql"
)

// DocInfoByPath returns the live doc at path without its text, or
// obs.NotFound: what a reference to a doc needs to say what it is.
func DocInfoByPath(ctx context.Context, conn *sql.Conn, path string) (Doc, error) {
	d, err := scanDoc(conn.QueryRowContext(ctx, `SELECT `+docCols+` FROM v_docs WHERE path = ? AND removed = 0`, path), false)
	if err != nil {
		return Doc{}, notFound(err, "read doc")
	}
	return d, nil
}

// DocInfoByID returns a doc by id without its text, removed or not, or
// obs.NotFound: what a handle on a doc names after a move.
func DocInfoByID(ctx context.Context, conn *sql.Conn, id int64) (Doc, error) {
	d, err := scanDoc(conn.QueryRowContext(ctx, `SELECT `+docCols+` FROM v_docs WHERE id = ?`, id), false)
	if err != nil {
		return Doc{}, notFound(err, "read doc by id")
	}
	return d, nil
}
