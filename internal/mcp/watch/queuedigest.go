package watch

import (
	"context"
	"fmt"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// queueDigest is the digest's line on queues: per queue, how many items
// were added, finished and put on the stuck pile in the window. "" when no
// queue moved.
func queueDigest(ctx context.Context, tx *workspace.Tx, f filter) (string, error) {
	w := windowCond(f, "at")
	rows, err := tx.Conn.QueryContext(ctx, `SELECT queue,
		sum(event = '`+store.ItemAdded+`'), sum(event = '`+store.ItemFinished+`'), sum(event IN ('`+store.ItemStuck+`', '`+store.ItemGaveUp+`'))
		FROM v_queue_events`+w.where()+` GROUP BY queue ORDER BY count(*) DESC, queue`, w.args...)
	if err != nil {
		return "", obs.E(obs.Internal, "tally queue events", err)
	}
	defer rows.Close()
	var parts []string
	n := 0
	for rows.Next() {
		var q string
		var added, finished, stuck int64
		if err := rows.Scan(&q, &added, &finished, &stuck); err != nil {
			return "", obs.E(obs.Internal, "read queue tally", err)
		}
		n++
		if n > 4 {
			continue
		}
		s := fmt.Sprintf("%s %d added, %d finished", q, added, finished)
		if stuck > 0 {
			s += fmt.Sprintf(", %d stuck", stuck)
		}
		parts = append(parts, s)
	}
	if err := rows.Err(); err != nil {
		return "", obs.E(obs.Internal, "tally queue events", err)
	}
	if n == 0 {
		return "", nil
	}
	if n > 4 {
		parts = append(parts, fmt.Sprintf("and %d more", n-4))
	}
	return "queues: " + strings.Join(parts, " · ") + " · queue op=list", nil
}
