package store

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

// Queue is one row of v_queues.
type Queue struct {
	Name         string
	Description  string
	LeaseMinutes int
	// LeaseMaxMinutes is the most one take or extend may ask for; 0 is
	// none set, and the lease is the most.
	LeaseMaxMinutes int
	Attempts        int
	PausedAt        time.Time // zero while running
	PausedBy        string
	PausedNote      string
	CreatedBy       string
	CreatedAt       time.Time
	RemovedAt       time.Time // zero while it exists
	// DescribedAt is when the description last changed; zero if never set.
	DescribedAt time.Time
	// EndedAt is when a bot that adds said that is all for now (queue
	// op=end), and EndedBy who; zero while nobody has, or since an item
	// was added or passed in.
	EndedAt time.Time
	EndedBy string
}

// Folder is the queue's folder, which every Grant and Rule on it names.
func (q Queue) Folder() string { return FolderQueue + q.Name + "/" }

// Lease is how long a take holds an item.
func (q Queue) Lease() time.Duration { return time.Duration(q.LeaseMinutes) * time.Minute }

// LeaseCap is the most one take or extend may ask for: lease_max when
// set, else the lease.
func (q Queue) LeaseCap() time.Duration {
	if q.LeaseMaxMinutes > q.LeaseMinutes {
		return time.Duration(q.LeaseMaxMinutes) * time.Minute
	}
	return q.Lease()
}

const queueCols = `name, description, lease_minutes, lease_max_minutes, attempts, paused_at, paused_by, paused_note, created_by, created_at, removed_at, described_at, ended_at, ended_by`

func scanQueue(row interface{ Scan(...any) error }) (Queue, error) {
	var q Queue
	var pausedAt, pausedBy, removedAt, describedAt, endedAt, endedBy sql.NullString
	var created string
	if err := row.Scan(&q.Name, &q.Description, &q.LeaseMinutes, &q.LeaseMaxMinutes, &q.Attempts, &pausedAt, &pausedBy, &q.PausedNote,
		&q.CreatedBy, &created, &removedAt, &describedAt, &endedAt, &endedBy); err != nil {
		return Queue{}, err
	}
	q.PausedBy, q.EndedBy = pausedBy.String, endedBy.String
	var err error
	if q.CreatedAt, err = ParseTime(created); err != nil {
		return Queue{}, err
	}
	if q.PausedAt, err = parseNullTime(pausedAt); err != nil {
		return Queue{}, err
	}
	if q.RemovedAt, err = parseNullTime(removedAt); err != nil {
		return Queue{}, err
	}
	if q.DescribedAt, err = parseNullTime(describedAt); err != nil {
		return Queue{}, err
	}
	if q.EndedAt, err = parseNullTime(endedAt); err != nil {
		return Queue{}, err
	}
	return q, nil
}

// InsertQueue adds a queue.
func InsertQueue(ctx context.Context, conn *sql.Conn, q Queue) error {
	_, err := conn.ExecContext(ctx,
		`INSERT INTO v_queues (name, description, lease_minutes, lease_max_minutes, attempts, created_by, created_at, described_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		q.Name, q.Description, q.LeaseMinutes, q.LeaseMaxMinutes, q.Attempts, q.CreatedBy, FormatTime(q.CreatedAt), nullTime(q.DescribedAt))
	if err != nil {
		return obs.E(obs.Internal, "insert queue", err)
	}
	return nil
}

// SaveQueue writes a queue's changeable fields as q holds them.
func SaveQueue(ctx context.Context, conn *sql.Conn, q Queue) error {
	_, err := conn.ExecContext(ctx,
		`UPDATE v_queues SET description = ?, lease_minutes = ?, lease_max_minutes = ?, attempts = ?, paused_at = ?, paused_by = ?, paused_note = ?, removed_at = ?, described_at = ?,
		 ended_at = ?, ended_by = ? WHERE name = ?`,
		q.Description, q.LeaseMinutes, q.LeaseMaxMinutes, q.Attempts, nullTime(q.PausedAt), nullString(q.PausedBy), q.PausedNote, nullTime(q.RemovedAt), nullTime(q.DescribedAt),
		nullTime(q.EndedAt), nullString(q.EndedBy), q.Name)
	if err != nil {
		return obs.E(obs.Internal, "save queue", err)
	}
	return nil
}

// QueueByName finds a queue, removed or not; obs.NotFound when there is
// none by that name.
func QueueByName(ctx context.Context, conn *sql.Conn, name string) (Queue, error) {
	q, err := scanQueue(conn.QueryRowContext(ctx, `SELECT `+queueCols+` FROM v_queues WHERE name = ?`, name))
	if errors.Is(err, sql.ErrNoRows) {
		return Queue{}, obs.E(obs.NotFound, "no such queue", nil)
	}
	if err != nil {
		return Queue{}, obs.E(obs.Internal, "read queue", err)
	}
	return q, nil
}

// Queues lists the queues that exist, by name.
func Queues(ctx context.Context, conn *sql.Conn) ([]Queue, error) {
	rows, err := conn.QueryContext(ctx, `SELECT `+queueCols+` FROM v_queues WHERE removed_at IS NULL ORDER BY name`)
	if err != nil {
		return nil, obs.E(obs.Internal, "list queues", err)
	}
	defer rows.Close()
	var out []Queue
	for rows.Next() {
		q, err := scanQueue(rows)
		if err != nil {
			return nil, obs.E(obs.Internal, "scan queue", err)
		}
		out = append(out, q)
	}
	if err := rows.Err(); err != nil {
		return nil, obs.E(obs.Internal, "list queues", err)
	}
	return out, nil
}

// QueueCount is how many queues exist, removed ones not counted.
func QueueCount(ctx context.Context, conn *sql.Conn) (int, error) {
	var n int
	if err := conn.QueryRowContext(ctx, `SELECT count(*) FROM v_queues WHERE removed_at IS NULL`).Scan(&n); err != nil {
		return 0, obs.E(obs.Internal, "count queues", err)
	}
	return n, nil
}

// QueueCounts is how many items of a queue stand in each state at a
// moment, lapsed leases computed as work.Effective computes them.
type QueueCounts struct {
	Waiting int // ready to take
	// Lapsed is how many of Waiting are there because a taker's lease
	// lapsed: still named to whoever held them, free to take.
	Lapsed  int
	Later   int // waiting, not before a time still to come
	Taken   int // held under a live lease
	Stuck   int
	Done    int
	Dropped int
	// OldestWaiting is when the longest-waiting ready item became ready;
	// zero when none waits.
	OldestWaiting time.Time
	// NextLater is the soonest a later item becomes ready, and
	// SoonestLeaseEnd the soonest a live lease ends; zero when none.
	NextLater       time.Time
	SoonestLeaseEnd time.Time
	// Routes is where the done items went; set only by AddQueueRoutes,
	// which the reads that show it call.
	Routes QueueRoutes
}

// Open is the items still needing work.
func (c QueueCounts) Open() int { return c.Waiting + c.Later + c.Taken + c.Stuck }

// effectiveState is work.Effective in SQL, over v_queue_items i joined to
// its queue q, with ?1 the moment.
const effectiveState = `CASE
	WHEN i.state = 'taken' AND i.lease_until <= ?1 THEN CASE WHEN i.attempts >= q.attempts THEN 'stuck' ELSE 'waiting' END
	WHEN i.state = 'waiting' AND i.ready_at > ?1 THEN 'later'
	ELSE i.state END`

// AllQueueCounts counts the items of every queue at now, by queue name, or
// of one queue when only is set. One grouped pass over the items.
func AllQueueCounts(ctx context.Context, conn *sql.Conn, now time.Time, only string) (map[string]QueueCounts, error) {
	rows, err := conn.QueryContext(ctx,
		`SELECT qn, st, count(*), min(CASE WHEN st IN ('waiting', 'later') THEN ready END), min(CASE WHEN st = 'taken' THEN lease END),
			sum(CASE WHEN st = 'waiting' AND tb != '' THEN 1 ELSE 0 END) FROM (
			SELECT q.name AS qn, `+effectiveState+` AS st, i.ready_at AS ready, i.lease_until AS lease, i.taken_by AS tb
			FROM v_queue_items i JOIN v_queues q ON q.name = i.queue WHERE ?2 = '' OR i.queue = ?2
		 ) GROUP BY qn, st`, FormatTime(now), only)
	if err != nil {
		return nil, obs.E(obs.Internal, "count queue items", err)
	}
	defer rows.Close()
	out := map[string]QueueCounts{}
	for rows.Next() {
		var name, st string
		var n, lapsed int
		var oldest, lease sql.NullString
		if err := rows.Scan(&name, &st, &n, &oldest, &lease, &lapsed); err != nil {
			return nil, obs.E(obs.Internal, "scan queue counts", err)
		}
		c := out[name]
		switch st {
		case "waiting":
			c.Waiting, c.Lapsed = n, lapsed
			if c.OldestWaiting, err = parseNullTime(oldest); err != nil {
				return nil, err
			}
		case "later":
			c.Later = n
			if c.NextLater, err = parseNullTime(oldest); err != nil {
				return nil, err
			}
		case "taken":
			c.Taken = n
			if c.SoonestLeaseEnd, err = parseNullTime(lease); err != nil {
				return nil, err
			}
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
		return nil, obs.E(obs.Internal, "count queue items", err)
	}
	return out, nil
}

// OpenQueueItems is how many items of a queue still need work, as
// written: the queue_open_items cap counts these.
func OpenQueueItems(ctx context.Context, conn *sql.Conn, queue string) (int, error) {
	var n int
	if err := conn.QueryRowContext(ctx,
		`SELECT count(*) FROM v_queue_items WHERE queue = ? AND state IN ('waiting', 'taken', 'stuck')`, queue).Scan(&n); err != nil {
		return 0, obs.E(obs.Internal, "count open queue items", err)
	}
	return n, nil
}

// QueueHolding is how many of a queue's items one principal holds under a
// live lease, and the soonest of those leases to end.
type QueueHolding struct {
	Principal  string
	N          int
	SoonestEnd time.Time
}

// QueueHoldings is who holds items under a live lease at now, by queue
// name, most items first; one queue when only is set. A lapsed lease is
// not a holding: reads show that item as waiting or stuck. One grouped
// pass over the taken items, which the holder index covers.
func QueueHoldings(ctx context.Context, conn *sql.Conn, now time.Time, only string) (map[string][]QueueHolding, error) {
	rows, err := conn.QueryContext(ctx,
		`SELECT queue, taken_by, count(*), min(lease_until) FROM v_queue_items
		 WHERE state = 'taken' AND lease_until > ?1 AND (?2 = '' OR queue = ?2)
		 GROUP BY queue, taken_by ORDER BY queue, count(*) DESC, min(lease_until), taken_by`, FormatTime(now), only)
	if err != nil {
		return nil, obs.E(obs.Internal, "list queue holdings", err)
	}
	defer rows.Close()
	out := map[string][]QueueHolding{}
	for rows.Next() {
		var queue, end string
		var h QueueHolding
		if err := rows.Scan(&queue, &h.Principal, &h.N, &end); err != nil {
			return nil, obs.E(obs.Internal, "scan queue holding", err)
		}
		if h.SoonestEnd, err = ParseTime(end); err != nil {
			return nil, err
		}
		out[queue] = append(out[queue], h)
	}
	if err := rows.Err(); err != nil {
		return nil, obs.E(obs.Internal, "list queue holdings", err)
	}
	return out, nil
}
