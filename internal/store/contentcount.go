package store

import (
	"context"
	"database/sql"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

// ContentCount is how much a visitor of a public workspace can read: the
// live notes and docs and the bot-made tables.
type ContentCount struct {
	Notes, Docs, Tables int
}

// CountContent counts the workspace's readable content.
func CountContent(ctx context.Context, conn *sql.Conn) (ContentCount, error) {
	var c ContentCount
	err := conn.QueryRowContext(ctx,
		`SELECT (SELECT count(*) FROM v_notes WHERE removed = 0), (SELECT count(*) FROM v_docs WHERE removed = 0)`).
		Scan(&c.Notes, &c.Docs)
	if err != nil {
		return c, obs.E(obs.Internal, "count content", err)
	}
	tables, err := BotTables(ctx, conn)
	c.Tables = len(tables)
	return c, err
}
