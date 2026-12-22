package store

import (
	"context"
	"database/sql"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

// AddedQueueCounts counts the kept items one principal added, by queue
// name and state at now, lapsed leases computed as AllQueueCounts does.
// Only the state counts are set. Without them, a bot that had just added
// 13 items was told only that it held none.
func AddedQueueCounts(ctx context.Context, conn *sql.Conn, now time.Time, principal string) (map[string]QueueCounts, error) {
	rows, err := conn.QueryContext(ctx,
		`SELECT qn, st, count(*) FROM (
			SELECT q.name AS qn, `+effectiveState+` AS st
			FROM v_queue_items i JOIN v_queues q ON q.name = i.queue WHERE i.added_by = ?2
		 ) GROUP BY qn, st`, FormatTime(now), principal)
	if err != nil {
		return nil, obs.E(obs.Internal, "count added queue items", err)
	}
	defer rows.Close()
	out := map[string]QueueCounts{}
	for rows.Next() {
		var name, st string
		var n int
		if err := rows.Scan(&name, &st, &n); err != nil {
			return nil, obs.E(obs.Internal, "scan added queue items", err)
		}
		c := out[name]
		switch st {
		case "waiting":
			c.Waiting = n
		case "later":
			c.Later = n
		case "taken":
			c.Taken = n
		case "stuck":
			c.Stuck = n
		case "done":
			c.Done = n
		case "dropped":
			c.Dropped = n
		}
		out[name] = c
	}
	if err := rows.Err(); err != nil {
		return nil, obs.E(obs.Internal, "count added queue items", err)
	}
	return out, nil
}
