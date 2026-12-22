package store

import (
	"context"
	"database/sql"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

// OpenThreadSaid returns what was said in the open threads on any of the
// anchors of one kind, oldest first: what find shows under a hit whose
// threads hold the words of a search. A thing holds a few threads, not
// thousands.
func OpenThreadSaid(ctx context.Context, conn *sql.Conn, kind string, anchors []string) ([]Comment, error) {
	if len(anchors) == 0 {
		return nil, nil
	}
	args := []any{kind}
	for _, a := range anchors {
		args = append(args, a)
	}
	marks := strings.TrimSuffix(strings.Repeat("?,", len(anchors)), ",")
	rows, err := conn.QueryContext(ctx, `SELECT `+prefixed("c.", commentCols)+` FROM v_comments c
		JOIN v_comment_threads t ON t.id = c.thread
		WHERE t.state = 'open' AND t.anchor_kind = ? AND t.anchor IN (`+marks+`) AND c.event = 'comment'
		ORDER BY c.id`, args...)
	if err != nil {
		return nil, obs.E(obs.Internal, "list open thread comments", err)
	}
	defer rows.Close()
	var out []Comment
	for rows.Next() {
		c, err := scanComment(rows)
		if err != nil {
			return nil, obs.E(obs.Internal, "read comment", err)
		}
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		return nil, obs.E(obs.Internal, "list open thread comments", err)
	}
	return out, nil
}
