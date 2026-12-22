package store

import (
	"context"
	"database/sql"
	"strconv"
	"strings"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

// Item events, as v_queue_events keeps them.
const (
	ItemAdded    = "added"
	ItemTaken    = "taken"
	ItemExtended = "extended"
	ItemFinished = "finished"
	ItemPassed   = "passed"
	ItemFailed   = "failed"
	ItemLapsed   = "lapsed"
	ItemStuck    = "stuck"
	ItemGaveUp   = "gave_up"
	ItemRequeued = "requeued"
	ItemDropped  = "dropped"
	ItemReleased = "released"
	ItemIssue    = "issue"
)

// QueueEvent is one entry of an item's journey.
type QueueEvent struct {
	ID        int64
	ItemID    int64
	JourneyID int64
	Queue     string
	At        time.Time
	Principal string // who acted; for a lapse, whose lease lapsed
	// Holder is, on a released event, whose hold ended; "" otherwise.
	Holder    string
	Event     string
	Note      string
	ToItem    int64
	Attempt   int
	Why       string
	RequestID string
}

// AddQueueEvent appends one event.
func AddQueueEvent(ctx context.Context, conn *sql.Conn, e QueueEvent) error {
	_, err := conn.ExecContext(ctx,
		`INSERT INTO v_queue_events (item_id, journey_id, queue, at, principal_id, holder, event, note, to_item, attempt, why, request_id)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		e.ItemID, e.JourneyID, e.Queue, FormatTime(e.At), e.Principal, e.Holder, e.Event, e.Note, nullID(e.ToItem), e.Attempt, e.Why, nullString(e.RequestID))
	if err != nil {
		return obs.E(obs.Internal, "insert queue event", err)
	}
	return nil
}

// ItemEvents is one item's events, oldest first.
func ItemEvents(ctx context.Context, conn *sql.Conn, itemID int64) ([]QueueEvent, error) {
	return queueEvents(ctx, conn, `WHERE item_id = ? ORDER BY id`, itemID)
}

// JourneyEvents is every event of a journey, oldest first: the line of
// items one first add began, across queues.
func JourneyEvents(ctx context.Context, conn *sql.Conn, journeyID int64) ([]QueueEvent, error) {
	return queueEvents(ctx, conn, `WHERE journey_id = ? ORDER BY id`, journeyID)
}

// QueueEventsSince is a queue's events at or after since, newest first, up
// to limit; queue "" is every queue.
func QueueEventsSince(ctx context.Context, conn *sql.Conn, queue string, since time.Time, limit int) ([]QueueEvent, error) {
	if queue == "" {
		return queueEvents(ctx, conn, `WHERE at >= ? ORDER BY id DESC LIMIT ?`, FormatTime(since), limit)
	}
	return queueEvents(ctx, conn, `WHERE queue = ? AND at >= ? ORDER BY id DESC LIMIT ?`, queue, FormatTime(since), limit)
}

func queueEvents(ctx context.Context, conn *sql.Conn, tail string, args ...any) ([]QueueEvent, error) {
	rows, err := conn.QueryContext(ctx,
		`SELECT id, item_id, journey_id, queue, at, principal_id, holder, event, note, to_item, attempt, why, request_id FROM v_queue_events `+tail, args...)
	if err != nil {
		return nil, obs.E(obs.Internal, "list queue events", err)
	}
	defer rows.Close()
	var out []QueueEvent
	for rows.Next() {
		var e QueueEvent
		var at string
		var to sql.NullInt64
		var req sql.NullString
		if err := rows.Scan(&e.ID, &e.ItemID, &e.JourneyID, &e.Queue, &at, &e.Principal, &e.Holder, &e.Event, &e.Note, &to, &e.Attempt, &e.Why, &req); err != nil {
			return nil, obs.E(obs.Internal, "scan queue event", err)
		}
		if e.At, err = ParseTime(at); err != nil {
			return nil, err
		}
		e.ToItem, e.RequestID = to.Int64, req.String
		out = append(out, e)
	}
	if err := rows.Err(); err != nil {
		return nil, obs.E(obs.Internal, "list queue events", err)
	}
	return out, nil
}

// Flow sources.
const (
	FlowFromQueue     = "queue"
	FlowFromPrincipal = "principal"
)

// Flow is one row of v_queue_flow: n items moved from a queue (or were
// added by a principal) to a queue on a day; ToQueue "" is finished there
// with no item passed on.
type Flow struct {
	Day      string
	FromKind string
	FromKey  string
	ToQueue  string
	N        int
}

// AddFlow counts n items moving on the day of at.
func AddFlow(ctx context.Context, conn *sql.Conn, at time.Time, fromKind, fromKey, toQueue string, n int) error {
	if n == 0 {
		return nil
	}
	_, err := conn.ExecContext(ctx,
		`INSERT INTO v_queue_flow (day, from_kind, from_key, to_queue, n) VALUES (?, ?, ?, ?, ?)
		 ON CONFLICT (day, from_kind, from_key, to_queue) DO UPDATE SET n = n + excluded.n`,
		at.UTC().Format("2006-01-02"), fromKind, fromKey, toQueue, n)
	if err != nil {
		return obs.E(obs.Internal, "count queue flow", err)
	}
	return nil
}

// FlowSince sums the flow from the day of since on, one row per edge.
func FlowSince(ctx context.Context, conn *sql.Conn, since time.Time) ([]Flow, error) {
	rows, err := conn.QueryContext(ctx,
		`SELECT from_kind, from_key, to_queue, sum(n) FROM v_queue_flow WHERE day >= ?
		 GROUP BY from_kind, from_key, to_queue ORDER BY from_kind DESC, from_key, to_queue`, since.UTC().Format("2006-01-02"))
	if err != nil {
		return nil, obs.E(obs.Internal, "read queue flow", err)
	}
	defer rows.Close()
	var out []Flow
	for rows.Next() {
		var f Flow
		if err := rows.Scan(&f.FromKind, &f.FromKey, &f.ToQueue, &f.N); err != nil {
			return nil, obs.E(obs.Internal, "scan queue flow", err)
		}
		out = append(out, f)
	}
	if err := rows.Err(); err != nil {
		return nil, obs.E(obs.Internal, "read queue flow", err)
	}
	return out, nil
}

// PruneQueueItems deletes up to limit done and dropped items finished
// before cut, with their events, oldest first, and says how many went.
// Waiting, taken and stuck items are never pruned; v_queue_flow keeps the
// counts.
func PruneQueueItems(ctx context.Context, conn *sql.Conn, cut time.Time, limit int) (int, error) {
	rows, err := conn.QueryContext(ctx,
		`SELECT id FROM v_queue_items WHERE state IN ('done', 'dropped') AND finished_at < ? ORDER BY finished_at LIMIT ?`, FormatTime(cut), limit)
	if err != nil {
		return 0, obs.E(obs.Internal, "find prunable queue items", err)
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return 0, obs.E(obs.Internal, "scan prunable queue item", err)
		}
		ids = append(ids, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, obs.E(obs.Internal, "find prunable queue items", err)
	}
	for _, id := range ids {
		if _, err := conn.ExecContext(ctx, `DELETE FROM v_work_refs WHERE from_kind = 'item' AND from_id = ?`, id); err != nil {
			return 0, obs.E(obs.Internal, "prune queue item references", err)
		}
		if _, err := conn.ExecContext(ctx, `DELETE FROM v_queue_events WHERE item_id = ?`, id); err != nil {
			return 0, obs.E(obs.Internal, "prune queue events", err)
		}
		if _, err := conn.ExecContext(ctx, `DELETE FROM v_queue_items WHERE id = ?`, id); err != nil {
			return 0, obs.E(obs.Internal, "prune queue item", err)
		}
	}
	return len(ids), nil
}

// PruneKept prunes, up to limit, the done and dropped items older than
// the workspace's items_kept setting. It does nothing while the setting
// is forever. Every write calls it, so pruning keeps pace a little at a
// time and never makes one write slow.
func PruneKept(ctx context.Context, conn *sql.Conn, now time.Time, limit int) (int, error) {
	kept, err := ItemsKept(ctx, conn)
	if err != nil || kept == ItemsKeptForever {
		return 0, err
	}
	days, err := strconv.Atoi(strings.TrimSuffix(kept, "d"))
	if err != nil || days < 1 {
		return 0, obs.E(obs.Internal, "read items_kept", err)
	}
	return PruneQueueItems(ctx, conn, now.AddDate(0, 0, -days), limit)
}

// LastAdd is when a queue last had an item added and by whom, and how
// many items ever came into it. At is zero when no item added to it is
// still kept.
type LastAdd struct {
	At    time.Time
	By    string
	Total int
}

// LastAdded is the queue's LastAdd: the newest item kept for the moment
// and adder, and v_queue_flow, which is never pruned, for the total.
func LastAdded(ctx context.Context, conn *sql.Conn, queue string) (LastAdd, error) {
	var l LastAdd
	var at, by sql.NullString
	err := conn.QueryRowContext(ctx, `SELECT added_at, added_by FROM v_queue_items WHERE queue = ? ORDER BY added_at DESC, id DESC LIMIT 1`, queue).Scan(&at, &by)
	if err != nil && err != sql.ErrNoRows {
		return l, obs.E(obs.Internal, "read a queue's last add", err)
	}
	if at.Valid {
		if l.At, err = ParseTime(at.String); err != nil {
			return l, obs.E(obs.Internal, "parse a queue's last add", err)
		}
		l.By = by.String
	}
	var n sql.NullInt64
	if err := conn.QueryRowContext(ctx, `SELECT sum(n) FROM v_queue_flow WHERE to_queue = ?`, queue).Scan(&n); err != nil {
		return l, obs.E(obs.Internal, "count a queue's adds", err)
	}
	l.Total = int(n.Int64)
	return l, nil
}
