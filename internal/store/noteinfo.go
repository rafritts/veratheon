package store

import (
	"context"
	"database/sql"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

// NoteInfo is what is known about a note without its body: enough to list
// it, place it and say how big it is.
type NoteInfo struct {
	ID        int64
	Path      string
	Title     string
	Version   int
	Author    string // principal id of the current version's author
	CreatedAt time.Time
	UpdatedAt time.Time
	Bytes     int
	Lines     int // newline-terminated lines; a last line without one counts too
}

// lineCount counts lines the way NoteInfo.Lines defines them, in SQL, so a
// listing never loads bodies.
const lineCount = `CASE WHEN body = '' THEN 0
	ELSE length(body) - length(replace(body, char(10), '')) + (substr(body, -1) <> char(10)) END`

const noteInfoCols = `id, path, title, version, author, created_at, updated_at, length(CAST(body AS BLOB)), ` + lineCount

func scanNoteInfo(row interface{ Scan(...any) error }) (NoteInfo, error) {
	var n NoteInfo
	var created, updated string
	if err := row.Scan(&n.ID, &n.Path, &n.Title, &n.Version, &n.Author, &created, &updated, &n.Bytes, &n.Lines); err != nil {
		return NoteInfo{}, err
	}
	var err error
	if n.CreatedAt, err = ParseTime(created); err != nil {
		return NoteInfo{}, err
	}
	n.UpdatedAt, err = ParseTime(updated)
	return n, err
}

// NoteInfoByPath returns the live note at path without its body, or
// obs.NotFound.
func NoteInfoByPath(ctx context.Context, conn *sql.Conn, path string) (NoteInfo, error) {
	n, err := scanNoteInfo(conn.QueryRowContext(ctx,
		`SELECT `+noteInfoCols+` FROM v_notes WHERE path = ? AND removed = 0`, path))
	if err != nil {
		return NoteInfo{}, notFound(err, "read note info")
	}
	return n, nil
}

// NoteInfosUnder returns every live note whose path starts with folder ("" for
// all), by path. A workspace holds thousands of notes, not millions, and
// callers group and cap what they show.
func NoteInfosUnder(ctx context.Context, conn *sql.Conn, folder string) ([]NoteInfo, error) {
	rows, err := conn.QueryContext(ctx,
		`SELECT `+noteInfoCols+` FROM v_notes WHERE removed = 0 AND substr(path, 1, length(?)) = ? ORDER BY path`,
		folder, folder)
	if err != nil {
		return nil, obs.E(obs.Internal, "list notes", err)
	}
	defer rows.Close()
	var out []NoteInfo
	for rows.Next() {
		n, err := scanNoteInfo(rows)
		if err != nil {
			return nil, obs.E(obs.Internal, "read note info", err)
		}
		out = append(out, n)
	}
	if err := rows.Err(); err != nil {
		return nil, obs.E(obs.Internal, "list notes", err)
	}
	return out, nil
}

// VersionInfo is one version of a note without its body.
type VersionInfo struct {
	Version   int
	Path      string // where the note was at this version
	Author    string
	CreatedAt time.Time
	Bytes     int
	Lines     int
	Event     string // one of the Event constants
	Why       string
}

// NoteVersions returns the versions of a note after the given one, oldest
// first, at most limit.
func NoteVersions(ctx context.Context, conn *sql.Conn, noteID int64, after, limit int) ([]VersionInfo, error) {
	rows, err := conn.QueryContext(ctx,
		`SELECT version, path, author, created_at, length(CAST(body AS BLOB)), `+lineCount+`, event, why
		 FROM v_note_versions WHERE note_id = ? AND version > ? ORDER BY version LIMIT ?`, noteID, after, limit)
	if err != nil {
		return nil, obs.E(obs.Internal, "list note versions", err)
	}
	defer rows.Close()
	var out []VersionInfo
	for rows.Next() {
		var v VersionInfo
		var at string
		if err := rows.Scan(&v.Version, &v.Path, &v.Author, &at, &v.Bytes, &v.Lines, &v.Event, &v.Why); err != nil {
			return nil, obs.E(obs.Internal, "read note version info", err)
		}
		if v.CreatedAt, err = ParseTime(at); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	if err := rows.Err(); err != nil {
		return nil, obs.E(obs.Internal, "list note versions", err)
	}
	return out, nil
}
