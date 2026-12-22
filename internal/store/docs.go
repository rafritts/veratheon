package store

import (
	"context"
	"database/sql"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

// Doc is the current version of a doc: what it is and which blob holds its
// bytes. The bytes themselves are in blob storage, never in the file.
type Doc struct {
	ID          int64
	Path        string
	Type        string // media type
	Size        int64
	SHA256      string // hex; names the blob
	Description string
	// Text is the extracted text, when HasText. TextNote says why there is
	// none, or that what there is was cut short.
	Text      string
	HasText   bool
	TextNote  string
	Version   int
	Author    string // principal id of the current version's author
	CreatedAt time.Time
	UpdatedAt time.Time
	Removed   bool
	// Event and Why describe the change that made this version; they are
	// stored with the version row.
	Event string
	Why   string
}

// The kinds of change a doc version records. A doc is never moved: it is
// filed again under the new path.
const (
	DocCreate   = "create"
	DocRevise   = "revise"
	DocDescribe = "describe"
	DocRestore  = "restore"
	DocRemove   = "remove"
	DocUndo     = "undo"
)

// docCols reads a Doc without its text; docTextCols adds the text.
const (
	docCols     = `id, path, type, size, sha256, description, text IS NOT NULL, text_note, version, author, created_at, updated_at, removed`
	docTextCols = docCols + `, coalesce(text, '')`
)

func scanDoc(row interface{ Scan(...any) error }, withText bool) (Doc, error) {
	var d Doc
	var created, updated string
	dest := []any{&d.ID, &d.Path, &d.Type, &d.Size, &d.SHA256, &d.Description, &d.HasText, &d.TextNote,
		&d.Version, &d.Author, &created, &updated, &d.Removed}
	if withText {
		dest = append(dest, &d.Text)
	}
	if err := row.Scan(dest...); err != nil {
		return Doc{}, err
	}
	var err error
	if d.CreatedAt, err = ParseTime(created); err != nil {
		return Doc{}, err
	}
	d.UpdatedAt, err = ParseTime(updated)
	return d, err
}

// DocByPath returns the live doc at path, text included, or obs.NotFound.
func DocByPath(ctx context.Context, conn *sql.Conn, path string) (Doc, error) {
	d, err := scanDoc(conn.QueryRowContext(ctx, `SELECT `+docTextCols+` FROM v_docs WHERE path = ? AND removed = 0`, path), true)
	if err != nil {
		return Doc{}, notFound(err, "read doc")
	}
	return d, nil
}

// RemovedDocByPath returns the doc most recently removed from path, text
// included, or obs.NotFound.
func RemovedDocByPath(ctx context.Context, conn *sql.Conn, path string) (Doc, error) {
	d, err := scanDoc(conn.QueryRowContext(ctx,
		`SELECT `+docTextCols+` FROM v_docs WHERE path = ? AND removed = 1 ORDER BY updated_at DESC, id DESC LIMIT 1`, path), true)
	if err != nil {
		return Doc{}, notFound(err, "read removed doc")
	}
	return d, nil
}

// DocsUnder returns every live doc whose path starts with folder ("" for
// all), by path, without text.
func DocsUnder(ctx context.Context, conn *sql.Conn, folder string) ([]Doc, error) {
	return queryDocs(ctx, conn, `SELECT `+docCols+` FROM v_docs WHERE removed = 0 AND substr(path, 1, length(?)) = ? ORDER BY path`,
		folder, folder)
}

// DocsWithHash returns the live docs whose current bytes have this hash,
// by path, without text: "an identical doc already filed elsewhere".
func DocsWithHash(ctx context.Context, conn *sql.Conn, sha256 string) ([]Doc, error) {
	return queryDocs(ctx, conn, `SELECT `+docCols+` FROM v_docs WHERE removed = 0 AND sha256 = ? ORDER BY path`, sha256)
}

func queryDocs(ctx context.Context, conn *sql.Conn, q string, args ...any) ([]Doc, error) {
	rows, err := conn.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, obs.E(obs.Internal, "list docs", err)
	}
	defer rows.Close()
	var out []Doc
	for rows.Next() {
		d, err := scanDoc(rows, false)
		if err != nil {
			return nil, obs.E(obs.Internal, "read doc row", err)
		}
		out = append(out, d)
	}
	if err := rows.Err(); err != nil {
		return nil, obs.E(obs.Internal, "list docs", err)
	}
	return out, nil
}

// CreateDoc files a new doc at version 1. A live doc already at the path
// is obs.Conflict.
func CreateDoc(ctx context.Context, conn *sql.Conn, d Doc, now time.Time) (Doc, error) {
	at := FormatTime(now)
	res, err := conn.ExecContext(ctx,
		`INSERT INTO v_docs (path, type, size, sha256, description, text, text_note, version, author, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, 1, ?, ?, ?) ON CONFLICT DO NOTHING`,
		d.Path, d.Type, d.Size, d.SHA256, d.Description, textValue(d), d.TextNote, d.Author, at, at)
	if err != nil {
		return Doc{}, obs.E(obs.Internal, "insert doc", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return Doc{}, obs.E(obs.Conflict, "a doc already exists at the path", nil)
	}
	if d.ID, err = res.LastInsertId(); err != nil {
		return Doc{}, obs.E(obs.Internal, "read new doc id", err)
	}
	d.Version, d.CreatedAt, d.UpdatedAt, d.Removed, d.Event = 1, now, now, false, DocCreate
	return d, insertDocVersion(ctx, conn, d)
}

// SaveDoc stores d as a new version of its doc, live or removed, if the
// doc is still at basedOn. A doc that has moved on is obs.Conflict; a path
// taken by another live doc is obs.Conflict too.
func SaveDoc(ctx context.Context, conn *sql.Conn, d Doc, basedOn int, now time.Time) (Doc, error) {
	res, err := conn.ExecContext(ctx,
		`UPDATE v_docs SET path = ?, type = ?, size = ?, sha256 = ?, description = ?, text = ?, text_note = ?,
		 removed = ?, version = version + 1, author = ?, updated_at = ? WHERE id = ? AND version = ?`,
		d.Path, d.Type, d.Size, d.SHA256, d.Description, textValue(d), d.TextNote, boolInt(d.Removed),
		d.Author, FormatTime(now), d.ID, basedOn)
	if err != nil {
		if isUnique(err) {
			return Doc{}, obs.E(obs.Conflict, "a live doc already exists at the path", nil)
		}
		return Doc{}, obs.E(obs.Internal, "update doc", err)
	}
	if k, _ := res.RowsAffected(); k == 0 {
		return Doc{}, obs.E(obs.Conflict, "doc is not at the version the change was based on", nil)
	}
	d.Version, d.UpdatedAt = basedOn+1, now
	return d, insertDocVersion(ctx, conn, d)
}

func textValue(d Doc) any {
	if !d.HasText {
		return nil
	}
	return d.Text
}

func insertDocVersion(ctx context.Context, conn *sql.Conn, d Doc) error {
	_, err := conn.ExecContext(ctx,
		`INSERT INTO v_doc_versions (doc_id, version, path, type, size, sha256, description, text, text_note, author, created_at, event, why)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		d.ID, d.Version, d.Path, d.Type, d.Size, d.SHA256, d.Description, textValue(d), d.TextNote, d.Author,
		FormatTime(d.UpdatedAt), d.Event, d.Why)
	if err != nil {
		return obs.E(obs.Internal, "insert doc version", err)
	}
	return nil
}
