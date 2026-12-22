package store

import (
	"context"
	"database/sql"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

const docVersionCols = `doc_id, version, path, type, size, sha256, description, text IS NOT NULL, text_note, author, created_at, event, why`

func scanDocVersion(row interface{ Scan(...any) error }, withText bool) (Doc, error) {
	var d Doc
	var at string
	dest := []any{&d.ID, &d.Version, &d.Path, &d.Type, &d.Size, &d.SHA256, &d.Description, &d.HasText, &d.TextNote,
		&d.Author, &at, &d.Event, &d.Why}
	if withText {
		dest = append(dest, &d.Text)
	}
	if err := row.Scan(dest...); err != nil {
		return Doc{}, err
	}
	var err error
	d.CreatedAt, err = ParseTime(at)
	d.UpdatedAt = d.CreatedAt
	d.Removed = d.Event == DocRemove
	return d, err
}

// DocVersion returns a doc as it was at version, text included, or
// obs.NotFound. CreatedAt and UpdatedAt are both when that version was
// made; Removed is whether that version removed it.
func DocVersion(ctx context.Context, conn *sql.Conn, docID int64, version int) (Doc, error) {
	d, err := scanDocVersion(conn.QueryRowContext(ctx,
		`SELECT `+docVersionCols+`, coalesce(text, '') FROM v_doc_versions WHERE doc_id = ? AND version = ?`, docID, version), true)
	if err != nil {
		return Doc{}, notFound(err, "read doc version")
	}
	return d, nil
}

// DocVersions returns the versions of a doc after the given one, oldest
// first, at most limit, without text.
func DocVersions(ctx context.Context, conn *sql.Conn, docID int64, after, limit int) ([]Doc, error) {
	rows, err := conn.QueryContext(ctx,
		`SELECT `+docVersionCols+` FROM v_doc_versions WHERE doc_id = ? AND version > ? ORDER BY version LIMIT ?`, docID, after, limit)
	if err != nil {
		return nil, obs.E(obs.Internal, "list doc versions", err)
	}
	defer rows.Close()
	var out []Doc
	for rows.Next() {
		d, err := scanDocVersion(rows, false)
		if err != nil {
			return nil, obs.E(obs.Internal, "read doc version row", err)
		}
		out = append(out, d)
	}
	if err := rows.Err(); err != nil {
		return nil, obs.E(obs.Internal, "list doc versions", err)
	}
	return out, nil
}

// DocText is what was extracted from one blob's bytes.
type DocText struct {
	Text    string
	HasText bool
	Note    string
}

// TextOfHash returns the text already extracted from bytes with this hash
// in any version of any doc, so identical bytes are not extracted twice.
// found is false when no version has these bytes.
func TextOfHash(ctx context.Context, conn *sql.Conn, sha256 string) (t DocText, found bool, err error) {
	err = conn.QueryRowContext(ctx,
		`SELECT coalesce(text, ''), text IS NOT NULL, text_note FROM v_doc_versions WHERE sha256 = ?
		 ORDER BY text IS NOT NULL DESC, created_at DESC LIMIT 1`, sha256).Scan(&t.Text, &t.HasText, &t.Note)
	if err == sql.ErrNoRows {
		return DocText{}, false, nil
	}
	if err != nil {
		return DocText{}, false, obs.E(obs.Internal, "read text of a blob", err)
	}
	return t, true, nil
}

// BlobRef is one blob a workspace references: its hash, size and type, and
// the newest path that names it, for a download name.
type BlobRef struct {
	SHA256 string
	Size   int64
	Type   string
	Path   string
}

// DocBlobs returns every distinct blob any version of any doc references,
// removed docs included, by hash. Every version stays fetchable, so this
// is the set the orphan sweep must keep.
func DocBlobs(ctx context.Context, conn *sql.Conn) ([]BlobRef, error) {
	rows, err := conn.QueryContext(ctx,
		`SELECT sha256, size, type, path FROM (
		   SELECT sha256, size, type, path, row_number() OVER (PARTITION BY sha256 ORDER BY created_at DESC, doc_id DESC) AS n
		   FROM v_doc_versions) WHERE n = 1 ORDER BY sha256`)
	if err != nil {
		return nil, obs.E(obs.Internal, "list doc blobs", err)
	}
	defer rows.Close()
	var out []BlobRef
	for rows.Next() {
		var b BlobRef
		if err := rows.Scan(&b.SHA256, &b.Size, &b.Type, &b.Path); err != nil {
			return nil, obs.E(obs.Internal, "read doc blob row", err)
		}
		out = append(out, b)
	}
	if err := rows.Err(); err != nil {
		return nil, obs.E(obs.Internal, "list doc blobs", err)
	}
	return out, nil
}
