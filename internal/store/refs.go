package store

import (
	"context"
	"database/sql"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

// StoredRef is one row of v_refs: a distinct reference in one version of a
// note, as it resolved when that version was written.
type StoredRef struct {
	NoteID   int64
	Version  int
	Written  string // "#finance/q3 L2-4"
	Line     int
	Sigil    string // "@" or "#"
	Name     string // "finance/q3"
	ToKind   string // principal, group, note, doc, table, row, missing
	ToKey    string
	Handle   string
	Resolved bool
	Relation string // RelationReplacedBy, RelationReplaces or ""
}

// SaveRefs stores the references of one version of a note.
func SaveRefs(ctx context.Context, conn *sql.Conn, rs []StoredRef) error {
	for _, r := range rs {
		_, err := conn.ExecContext(ctx,
			`INSERT INTO v_refs (note_id, version, written, line, sigil, name, to_kind, to_key, handle, resolved, relation)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			 ON CONFLICT DO UPDATE SET relation = excluded.relation WHERE excluded.relation <> '' AND relation = ''`,
			r.NoteID, r.Version, r.Written, r.Line, r.Sigil, r.Name, r.ToKind, r.ToKey, r.Handle, boolInt(r.Resolved), r.Relation)
		if err != nil {
			return obs.E(obs.Internal, "store references", err)
		}
	}
	return nil
}

// Referrer is a live note whose current version refers to something.
type Referrer struct {
	NoteID  int64
	Path    string
	Version int
	Written []string // the references as written, in order
}

// ReferrersOf returns the live notes other than self whose current version
// refers with # to path, or through a handle to the item of that kind
// ("note" or "doc") and id, by path. id 0 matches by path alone.
func ReferrersOf(ctx context.Context, conn *sql.Conn, path, kind string, id, self int64) ([]Referrer, error) {
	rows, err := conn.QueryContext(ctx,
		`SELECT n.id, n.path, n.version, r.written
		 FROM v_refs r JOIN v_notes n ON n.id = r.note_id AND n.version = r.version AND n.removed = 0
		 WHERE n.id <> ? AND r.sigil = '#' AND (
		       (r.name = ? AND r.handle = '')
		    OR (? <> 0 AND r.handle <> '' AND r.to_kind = ? AND r.to_key = CAST(? AS TEXT)))
		 ORDER BY n.path, r.line, r.written`, self, path, id, kind, id)
	if err != nil {
		return nil, obs.E(obs.Internal, "list referrers", err)
	}
	defer rows.Close()
	var out []Referrer
	for rows.Next() {
		var id int64
		var p, w string
		var v int
		if err := rows.Scan(&id, &p, &v, &w); err != nil {
			return nil, obs.E(obs.Internal, "read referrer", err)
		}
		if n := len(out); n > 0 && out[n-1].NoteID == id {
			out[n-1].Written = append(out[n-1].Written, w)
			continue
		}
		out = append(out, Referrer{NoteID: id, Path: p, Version: v, Written: []string{w}})
	}
	if err := rows.Err(); err != nil {
		return nil, obs.E(obs.Internal, "list referrers", err)
	}
	return out, nil
}

// ReferrersOfKey returns the live notes whose current version refers to a
// principal, group, table or row by its key, by path.
func ReferrersOfKey(ctx context.Context, conn *sql.Conn, kind, key string) ([]Referrer, error) {
	rows, err := conn.QueryContext(ctx,
		`SELECT n.id, n.path, n.version, r.written
		 FROM v_refs r JOIN v_notes n ON n.id = r.note_id AND n.version = r.version AND n.removed = 0
		 WHERE r.to_kind = ? AND r.to_key = ?
		 ORDER BY n.path, r.line, r.written`, kind, key)
	if err != nil {
		return nil, obs.E(obs.Internal, "list referrers by key", err)
	}
	defer rows.Close()
	var out []Referrer
	for rows.Next() {
		var r Referrer
		var w string
		if err := rows.Scan(&r.NoteID, &r.Path, &r.Version, &w); err != nil {
			return nil, obs.E(obs.Internal, "read referrer", err)
		}
		if n := len(out); n > 0 && out[n-1].NoteID == r.NoteID {
			out[n-1].Written = append(out[n-1].Written, w)
			continue
		}
		r.Written = []string{w}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, obs.E(obs.Internal, "list referrers by key", err)
	}
	return out, nil
}

// RefsOf returns the stored references of one version of a note, in the
// order they appear.
func RefsOf(ctx context.Context, conn *sql.Conn, noteID int64, version int) ([]StoredRef, error) {
	rows, err := conn.QueryContext(ctx,
		`SELECT written, line, sigil, name, to_kind, to_key, handle, resolved FROM v_refs
		 WHERE note_id = ? AND version = ? ORDER BY line, written`, noteID, version)
	if err != nil {
		return nil, obs.E(obs.Internal, "list references", err)
	}
	defer rows.Close()
	var out []StoredRef
	for rows.Next() {
		r := StoredRef{NoteID: noteID, Version: version}
		var resolved int
		if err := rows.Scan(&r.Written, &r.Line, &r.Sigil, &r.Name, &r.ToKind, &r.ToKey, &r.Handle, &resolved); err != nil {
			return nil, obs.E(obs.Internal, "read reference", err)
		}
		r.Resolved = resolved == 1
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, obs.E(obs.Internal, "list references", err)
	}
	return out, nil
}

// HandleUsers counts the live notes whose current version uses a handle.
func HandleUsers(ctx context.Context, conn *sql.Conn, handle string) (int, error) {
	var n int
	err := conn.QueryRowContext(ctx,
		`SELECT count(DISTINCT n.id) FROM v_refs r
		 JOIN v_notes n ON n.id = r.note_id AND n.version = r.version AND n.removed = 0
		 WHERE r.handle = ? COLLATE NOCASE`, handle).Scan(&n)
	if err != nil {
		return 0, obs.E(obs.Internal, "count handle users", err)
	}
	return n, nil
}
