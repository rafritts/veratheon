package store

import (
	"context"
	"database/sql"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

// NoteLoad is one note op=load: who made it, the notes it made, and when
// it was taken back, if it was.
type NoteLoad struct {
	ID          int64
	PrincipalID string
	At          time.Time
	RequestID   string
	Why         string
	File        string
	Notes       int
	Undone      bool
	UndoneAt    time.Time
	UndoneBy    string
}

// InsertNoteLoad records a load and the notes it made.
func InsertNoteLoad(ctx context.Context, conn *sql.Conn, l NoteLoad, noteIDs []int64) (int64, error) {
	res, err := conn.ExecContext(ctx,
		`INSERT INTO v_note_loads (principal_id, at, request_id, why, file, notes) VALUES (?, ?, ?, ?, ?, ?)`,
		l.PrincipalID, FormatTime(l.At), l.RequestID, l.Why, l.File, len(noteIDs))
	if err != nil {
		return 0, obs.E(obs.StoreUnreachable, "insert a note load", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, obs.E(obs.StoreUnreachable, "read a note load's id", err)
	}
	for _, n := range noteIDs {
		if _, err := conn.ExecContext(ctx, `INSERT INTO v_note_load_notes (load_id, note_id) VALUES (?, ?)`, id, n); err != nil {
			return 0, obs.E(obs.StoreUnreachable, "insert a note of a load", err)
		}
	}
	return id, nil
}

// NoteLoadByID reads a load, or obs.NotFound.
func NoteLoadByID(ctx context.Context, conn *sql.Conn, id int64) (NoteLoad, error) {
	var l NoteLoad
	var at string
	var undoneAt, undoneBy sql.NullString
	err := conn.QueryRowContext(ctx,
		`SELECT id, principal_id, at, request_id, why, file, notes, undone_at, undone_by FROM v_note_loads WHERE id = ?`, id).
		Scan(&l.ID, &l.PrincipalID, &at, &l.RequestID, &l.Why, &l.File, &l.Notes, &undoneAt, &undoneBy)
	if err != nil {
		return NoteLoad{}, notFound(err, "read a note load")
	}
	if l.At, err = ParseTime(at); err != nil {
		return NoteLoad{}, err
	}
	if undoneAt.Valid {
		l.Undone, l.UndoneBy = true, undoneBy.String
		if l.UndoneAt, err = ParseTime(undoneAt.String); err != nil {
			return NoteLoad{}, err
		}
	}
	return l, nil
}

// NoteLoadNotes is the ids of the notes a load made, in the order made.
func NoteLoadNotes(ctx context.Context, conn *sql.Conn, id int64) ([]int64, error) {
	rows, err := conn.QueryContext(ctx, `SELECT note_id FROM v_note_load_notes WHERE load_id = ? ORDER BY note_id`, id)
	if err != nil {
		return nil, obs.E(obs.StoreUnreachable, "list a load's notes", err)
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var n int64
		if err := rows.Scan(&n); err != nil {
			return nil, obs.E(obs.StoreUnreachable, "read a load's note", err)
		}
		out = append(out, n)
	}
	if err := rows.Err(); err != nil {
		return nil, obs.E(obs.StoreUnreachable, "list a load's notes", err)
	}
	return out, nil
}

// MarkNoteLoadUndone records that a load was taken back.
func MarkNoteLoadUndone(ctx context.Context, conn *sql.Conn, id int64, by string, at time.Time) error {
	if _, err := conn.ExecContext(ctx, `UPDATE v_note_loads SET undone_at = ?, undone_by = ? WHERE id = ?`, FormatTime(at), by, id); err != nil {
		return obs.E(obs.StoreUnreachable, "mark a note load undone", err)
	}
	return nil
}

// NoteByID reads a note by id, removed or not.
func NoteByID(ctx context.Context, conn *sql.Conn, id int64) (Note, error) {
	var n Note
	var created, updated string
	var removed int
	err := conn.QueryRowContext(ctx,
		`SELECT id, path, title, body, version, author, created_at, updated_at, removed FROM v_notes WHERE id = ?`, id).
		Scan(&n.ID, &n.Path, &n.Title, &n.Body, &n.Version, &n.Author, &created, &updated, &removed)
	if err != nil {
		return Note{}, notFound(err, "read note by id")
	}
	n.Removed = removed == 1
	if n.CreatedAt, err = ParseTime(created); err != nil {
		return Note{}, err
	}
	n.UpdatedAt, err = ParseTime(updated)
	return n, err
}
