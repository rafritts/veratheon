package store

import (
	"context"
	"database/sql"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

// Former is a live note or doc that once answered to a path it no longer
// has: it moved from there, or it declares that path as a plain-text
// source (the file it was made from before it moved in).
type Former struct {
	Kind  string // note or doc
	Path  string // where it is now
	Moved bool   // false: the old path is a declared source
}

// FormerHolders is every live note or doc that was at path, or names path
// as its source, by where it is now.
func FormerHolders(ctx context.Context, conn *sql.Conn, path string) ([]Former, error) {
	rows, err := conn.QueryContext(ctx,
		`SELECT 'note', n.path, 1 FROM v_notes n
		  WHERE n.removed = 0 AND n.path <> ?1 AND EXISTS (SELECT 1 FROM v_note_versions v WHERE v.note_id = n.id AND v.path = ?1)
		 UNION
		 SELECT 'doc', d.path, 1 FROM v_docs d
		  WHERE d.removed = 0 AND d.path <> ?1 AND EXISTS (SELECT 1 FROM v_doc_versions v WHERE v.doc_id = d.id AND v.path = ?1)
		 UNION
		 SELECT 'note', n.path, 0 FROM v_links l JOIN v_notes n ON l.from_kind = 'note' AND n.id = CAST(l.from_key AS INTEGER) AND n.removed = 0
		  WHERE l.to_kind = 'text' AND l.to_key = ?1
		 UNION
		 SELECT 'doc', d.path, 0 FROM v_links l JOIN v_docs d ON l.from_kind = 'doc' AND d.id = CAST(l.from_key AS INTEGER) AND d.removed = 0
		  WHERE l.to_kind = 'text' AND l.to_key = ?1
		 ORDER BY 2 LIMIT 20`, path)
	if err != nil {
		return nil, obs.E(obs.Internal, "find what was at a path", err)
	}
	defer rows.Close()
	var out []Former
	for rows.Next() {
		var f Former
		if err := rows.Scan(&f.Kind, &f.Path, &f.Moved); err != nil {
			return nil, obs.E(obs.Internal, "find what was at a path", err)
		}
		out = append(out, f)
	}
	return out, rows.Err()
}
