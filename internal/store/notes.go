package store

import (
	"context"
	"database/sql"
	"strings"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

// Note is the current version of a note.
type Note struct {
	ID        int64
	Path      string
	Title     string
	Body      string
	Version   int
	Author    string // principal id of the current version's author
	CreatedAt time.Time
	UpdatedAt time.Time
	Removed   bool
	// Event and Why describe the change that made this version: one of
	// the Event constants, and the caller's reason if it gave one. They are
	// stored with the version row.
	Event string
	Why   string
}

// The kinds of change a version records.
const (
	EventCreate  = "create"
	EventWrite   = "write"
	EventEdit    = "edit"
	EventRestore = "restore"
	EventMove    = "move"
	EventRemove  = "remove"
	EventUndo    = "undo"
)

// NoteByPath returns the live note at path, or obs.NotFound.
func NoteByPath(ctx context.Context, conn *sql.Conn, path string) (Note, error) {
	var n Note
	var created, updated string
	err := conn.QueryRowContext(ctx,
		`SELECT id, path, title, body, version, author, created_at, updated_at
		 FROM v_notes WHERE path = ? AND removed = 0`, path).
		Scan(&n.ID, &n.Path, &n.Title, &n.Body, &n.Version, &n.Author, &created, &updated)
	if err != nil {
		return Note{}, notFound(err, "read note")
	}
	if n.CreatedAt, err = ParseTime(created); err != nil {
		return Note{}, err
	}
	n.UpdatedAt, err = ParseTime(updated)
	return n, err
}

// InsertNote files a new note at version 1. A live note already at the
// path is obs.Conflict: someone created it first.
func InsertNote(ctx context.Context, conn *sql.Conn, path, title, body, author string, now time.Time) (Note, error) {
	return CreateNote(ctx, conn, Note{Path: path, Title: title, Body: body, Author: author}, now)
}

// CreateNote is InsertNote for a Note value, so the first version can carry
// a why.
func CreateNote(ctx context.Context, conn *sql.Conn, n Note, now time.Time) (Note, error) {
	path, title, body, author := n.Path, n.Title, n.Body, n.Author
	at := FormatTime(now)
	res, err := conn.ExecContext(ctx,
		`INSERT INTO v_notes (path, title, body, version, author, created_at, updated_at)
		 VALUES (?, ?, ?, 1, ?, ?, ?) ON CONFLICT DO NOTHING`, path, title, body, author, at, at)
	if err != nil {
		return Note{}, obs.E(obs.Internal, "insert note", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return Note{}, obs.E(obs.Conflict, "a note already exists at the path", nil)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return Note{}, obs.E(obs.Internal, "read new note id", err)
	}
	n = Note{ID: id, Path: path, Title: title, Body: body, Version: 1, Author: author, CreatedAt: now, UpdatedAt: now,
		Event: EventCreate, Why: n.Why}
	return n, insertNoteVersion(ctx, conn, n)
}

// UpdateNote stores a new version of a live note, if it is still at
// basedOn: its path, title and body as n has them. A note that has moved on
// is obs.Conflict; carrying a change across is the note verb's business,
// not this function's. n.Event defaults to EventWrite.
func UpdateNote(ctx context.Context, conn *sql.Conn, n Note, basedOn int, now time.Time) (Note, error) {
	return saveNote(ctx, conn, n, basedOn, now, `AND removed = 0`)
}

// SetNoteState stores a new version of a note, live or removed, that
// removes it (n.Removed) or brings it back. The path must be free for a
// note brought back; the caller checks, and a clash is obs.Conflict.
func SetNoteState(ctx context.Context, conn *sql.Conn, n Note, basedOn int, now time.Time) (Note, error) {
	return saveNote(ctx, conn, n, basedOn, now, ``)
}

func saveNote(ctx context.Context, conn *sql.Conn, n Note, basedOn int, now time.Time, live string) (Note, error) {
	if n.Event == "" {
		n.Event = EventWrite
	}
	res, err := conn.ExecContext(ctx,
		`UPDATE v_notes SET path = ?, title = ?, body = ?, removed = ?, version = version + 1, author = ?, updated_at = ?
		 WHERE id = ? AND version = ? `+live,
		n.Path, n.Title, n.Body, boolInt(n.Removed), n.Author, FormatTime(now), n.ID, basedOn)
	if err != nil {
		if isUnique(err) {
			return Note{}, obs.E(obs.Conflict, "a live note already exists at the path", nil)
		}
		return Note{}, obs.E(obs.Internal, "update note", err)
	}
	if k, _ := res.RowsAffected(); k == 0 {
		return Note{}, obs.E(obs.Conflict, "note is not at the version the change was based on", nil)
	}
	n.Version, n.UpdatedAt = basedOn+1, now
	return n, insertNoteVersion(ctx, conn, n)
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func isUnique(err error) bool { return strings.Contains(err.Error(), "UNIQUE constraint failed") }

// RemovedNoteByPath returns the note most recently removed from path, or
// obs.NotFound.
func RemovedNoteByPath(ctx context.Context, conn *sql.Conn, path string) (Note, error) {
	var n Note
	var created, updated string
	err := conn.QueryRowContext(ctx,
		`SELECT id, path, title, body, version, author, created_at, updated_at
		 FROM v_notes WHERE path = ? AND removed = 1 ORDER BY updated_at DESC, id DESC LIMIT 1`, path).
		Scan(&n.ID, &n.Path, &n.Title, &n.Body, &n.Version, &n.Author, &created, &updated)
	if err != nil {
		return Note{}, notFound(err, "read removed note")
	}
	n.Removed = true
	if n.CreatedAt, err = ParseTime(created); err != nil {
		return Note{}, err
	}
	n.UpdatedAt, err = ParseTime(updated)
	return n, err
}

func insertNoteVersion(ctx context.Context, conn *sql.Conn, n Note) error {
	if n.Event == "" {
		n.Event = EventWrite
	}
	_, err := conn.ExecContext(ctx,
		`INSERT INTO v_note_versions (note_id, version, path, title, body, author, created_at, event, why)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		n.ID, n.Version, n.Path, n.Title, n.Body, n.Author, FormatTime(n.UpdatedAt), n.Event, n.Why)
	if err != nil {
		return obs.E(obs.Internal, "insert note version", err)
	}
	return nil
}

// NoteVersion returns a note as it was at version, from v_note_versions,
// or obs.NotFound. ID is the note's; CreatedAt and UpdatedAt are both the
// time that version was made. Removed is whether that version removed it.
func NoteVersion(ctx context.Context, conn *sql.Conn, noteID int64, version int) (Note, error) {
	n := Note{ID: noteID, Version: version}
	var at string
	err := conn.QueryRowContext(ctx,
		`SELECT path, title, body, author, created_at, event, why FROM v_note_versions WHERE note_id = ? AND version = ?`,
		noteID, version).Scan(&n.Path, &n.Title, &n.Body, &n.Author, &at, &n.Event, &n.Why)
	if err != nil {
		return Note{}, notFound(err, "read note version")
	}
	n.Removed = n.Event == EventRemove
	n.CreatedAt, err = ParseTime(at)
	n.UpdatedAt = n.CreatedAt
	return n, err
}

// NoteBodiesContaining returns the path, id and body of every live note
// whose body contains text, by path. It narrows a scan for references to
// one note, which the caller then parses.
func NoteBodiesContaining(ctx context.Context, conn *sql.Conn, text string) ([]Note, error) {
	rows, err := conn.QueryContext(ctx,
		`SELECT id, path, body FROM v_notes WHERE removed = 0 AND instr(body, ?) > 0 ORDER BY path`, text)
	if err != nil {
		return nil, obs.E(obs.Internal, "scan note bodies", err)
	}
	defer rows.Close()
	var out []Note
	for rows.Next() {
		var n Note
		if err := rows.Scan(&n.ID, &n.Path, &n.Body); err != nil {
			return nil, obs.E(obs.Internal, "read note body", err)
		}
		out = append(out, n)
	}
	if err := rows.Err(); err != nil {
		return nil, obs.E(obs.Internal, "scan note bodies", err)
	}
	return out, nil
}
