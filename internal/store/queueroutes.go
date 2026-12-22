package store

import (
	"context"
	"database/sql"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

// QueueRoutes is where a queue's done items went: how many were passed on
// to another queue and how many sent back to the queue they came from,
// each also by the queue they went to. An item that went both ways counts
// in both. Without the split, a closer that sent an undrafted lead back to
// vetting saw the outreach queue count it among its drafts done.
type QueueRoutes struct {
	PassedOn, SentBack     int
	PassedOnTo, SentBackTo map[string]int
}

// AllQueueRoutes is the routes of every queue's done items that are kept,
// by queue name, or of one queue when only is set. A pass is back when
// the new item's queue is the queue of the done item's parent.
func AllQueueRoutes(ctx context.Context, conn *sql.Conn, only string) (map[string]QueueRoutes, error) {
	const routes = `SELECT d.queue AS qn, d.id AS did, c.queue AS cq, CASE WHEN c.queue = p.queue THEN 1 ELSE 0 END AS back
		FROM v_queue_items d JOIN v_queue_items c ON c.parent_id = d.id LEFT JOIN v_queue_items p ON p.id = d.parent_id
		WHERE d.state = 'done' AND (?1 = '' OR d.queue = ?1)`
	out := map[string]QueueRoutes{}
	get := func(name string) QueueRoutes {
		r, ok := out[name]
		if !ok {
			r = QueueRoutes{PassedOnTo: map[string]int{}, SentBackTo: map[string]int{}}
		}
		return r
	}
	rows, err := conn.QueryContext(ctx, `SELECT qn, cq, back, count(DISTINCT did) FROM (`+routes+`) GROUP BY qn, cq, back`, only)
	if err != nil {
		return nil, obs.E(obs.Internal, "count queue routes", err)
	}
	defer rows.Close()
	for rows.Next() {
		var name, to string
		var back bool
		var n int
		if err := rows.Scan(&name, &to, &back, &n); err != nil {
			return nil, obs.E(obs.Internal, "scan queue routes", err)
		}
		r := get(name)
		if back {
			r.SentBackTo[to] = n
		} else {
			r.PassedOnTo[to] = n
		}
		out[name] = r
	}
	if err := rows.Err(); err != nil {
		return nil, obs.E(obs.Internal, "count queue routes", err)
	}
	totals, err := conn.QueryContext(ctx, `SELECT qn, back, count(DISTINCT did) FROM (`+routes+`) GROUP BY qn, back`, only)
	if err != nil {
		return nil, obs.E(obs.Internal, "total queue routes", err)
	}
	defer totals.Close()
	for totals.Next() {
		var name string
		var back bool
		var n int
		if err := totals.Scan(&name, &back, &n); err != nil {
			return nil, obs.E(obs.Internal, "scan queue route totals", err)
		}
		r := get(name)
		if back {
			r.SentBack = n
		} else {
			r.PassedOn = n
		}
		out[name] = r
	}
	if err := totals.Err(); err != nil {
		return nil, obs.E(obs.Internal, "total queue routes", err)
	}
	return out, nil
}

// AddQueueRoutes sets the Routes of each queue's counts, of one queue when
// only is set.
func AddQueueRoutes(ctx context.Context, conn *sql.Conn, counts map[string]QueueCounts, only string) error {
	routes, err := AllQueueRoutes(ctx, conn, only)
	if err != nil {
		return err
	}
	for name, r := range routes {
		c := counts[name]
		c.Routes = r
		counts[name] = c
	}
	return nil
}

// SentBackItems is which of the given done items were sent back: one of
// their passes added an item to the queue their parent was in.
func SentBackItems(ctx context.Context, conn *sql.Conn, ids []int64) (map[int64]bool, error) {
	out := map[int64]bool{}
	if len(ids) == 0 {
		return out, nil
	}
	args := make([]any, len(ids))
	marks := make([]string, len(ids))
	for k, id := range ids {
		args[k], marks[k] = id, "?"
	}
	rows, err := conn.QueryContext(ctx, `SELECT DISTINCT d.id FROM v_queue_items d
		JOIN v_queue_items c ON c.parent_id = d.id JOIN v_queue_items p ON p.id = d.parent_id
		WHERE d.state = 'done' AND c.queue = p.queue AND d.id IN (`+strings.Join(marks, ", ")+`)`, args...)
	if err != nil {
		return nil, obs.E(obs.Internal, "find items sent back", err)
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, obs.E(obs.Internal, "scan items sent back", err)
		}
		out[id] = true
	}
	if err := rows.Err(); err != nil {
		return nil, obs.E(obs.Internal, "find items sent back", err)
	}
	return out, nil
}
