package store

import (
	"context"
	"database/sql"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

// OpenThreadsOnTable counts the open threads on a table and on its rows.
func OpenThreadsOnTable(ctx context.Context, conn *sql.Conn, table string) (int, error) {
	var n int
	err := conn.QueryRowContext(ctx,
		`SELECT count(*) FROM v_comment_threads WHERE state = 'open' AND (
		   (anchor_kind = 'table' AND anchor = ?) OR (anchor_kind = 'row' AND instr(anchor, ?) = 1))`,
		table, table+"/").Scan(&n)
	if err != nil {
		return 0, obs.E(obs.Internal, "count open comment threads on a table", err)
	}
	return n, nil
}

// OpenThreadsUnder counts the open threads on the notes, docs and folders
// under folder, the folder itself included.
func OpenThreadsUnder(ctx context.Context, conn *sql.Conn, folder string) (int, error) {
	var n int
	err := conn.QueryRowContext(ctx,
		`SELECT count(*) FROM v_comment_threads WHERE state = 'open'
		   AND anchor_kind IN ('note', 'doc', 'folder') AND instr(anchor, ?) = 1`, folder).Scan(&n)
	if err != nil {
		return 0, obs.E(obs.Internal, "count open comment threads under a folder", err)
	}
	return n, nil
}
