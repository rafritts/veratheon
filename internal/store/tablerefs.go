package store

import (
	"context"
	"database/sql"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

// ReferrersOfTable returns the live notes whose current version refers to
// a table or to one of its rows, by path.
func ReferrersOfTable(ctx context.Context, conn *sql.Conn, table string) ([]Referrer, error) {
	rows, err := conn.QueryContext(ctx,
		`SELECT n.id, n.path, n.version, r.written
		 FROM v_refs r JOIN v_notes n ON n.id = r.note_id AND n.version = r.version AND n.removed = 0
		 WHERE (r.to_kind = 'table' AND r.to_key = ?) OR (r.to_kind = 'row' AND instr(r.to_key, ?) = 1)
		 ORDER BY n.path, r.line, r.written`, table, table+"/")
	if err != nil {
		return nil, obs.E(obs.Internal, "list referrers of a table", err)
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
		return nil, obs.E(obs.Internal, "list referrers of a table", err)
	}
	return out, nil
}
