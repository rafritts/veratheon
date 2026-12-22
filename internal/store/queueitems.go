package store

import (
	"context"
	"database/sql"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

// QueueItem is one row of v_queue_items. State is as written; work.Effective
// says how it stands now.
type QueueItem struct {
	ID         int64
	Queue      string
	Title      string
	Payload    string
	Key        string
	State      string
	ReadyAt    time.Time
	Attempts   int
	TakenBy    string
	TakenAt    time.Time
	LeaseUntil time.Time
	Progress   string
	ProgressAt time.Time
	Result     string
	Reason     string
	FinishedBy string
	FinishedAt time.Time
	ParentID   int64
	JourneyID  int64
	IssueID    int64
	AddedBy    string
	AddedAt    time.Time
	ChangedAt  time.Time
}

const queueItemCols = `id, queue, title, payload, key, state, ready_at, attempts, taken_by, taken_at, lease_until, progress, progress_at, result, reason, finished_by, finished_at, parent_id, journey_id, issue_id, added_by, added_at, changed_at`

func scanQueueItem(row interface{ Scan(...any) error }) (QueueItem, error) {
	var i QueueItem
	var key, takenBy, takenAt, lease, progressAt, finishedBy, finishedAt sql.NullString
	var parent, issue sql.NullInt64
	var ready, added, changed string
	if err := row.Scan(&i.ID, &i.Queue, &i.Title, &i.Payload, &key, &i.State, &ready, &i.Attempts, &takenBy, &takenAt, &lease,
		&i.Progress, &progressAt, &i.Result, &i.Reason, &finishedBy, &finishedAt, &parent, &i.JourneyID, &issue,
		&i.AddedBy, &added, &changed); err != nil {
		return QueueItem{}, err
	}
	i.Key, i.TakenBy, i.FinishedBy = key.String, takenBy.String, finishedBy.String
	i.ParentID, i.IssueID = parent.Int64, issue.Int64
	var err error
	for _, t := range []struct {
		dst *time.Time
		src sql.NullString
	}{{&i.TakenAt, takenAt}, {&i.LeaseUntil, lease}, {&i.ProgressAt, progressAt}, {&i.FinishedAt, finishedAt},
		{&i.ReadyAt, sql.NullString{String: ready, Valid: true}}, {&i.AddedAt, sql.NullString{String: added, Valid: true}},
		{&i.ChangedAt, sql.NullString{String: changed, Valid: true}}} {
		if *t.dst, err = parseNullTime(t.src); err != nil {
			return QueueItem{}, err
		}
	}
	return i, nil
}

// InsertQueueItem adds an item and returns its id. An item with no journey
// starts its own: its journey is its id.
func InsertQueueItem(ctx context.Context, conn *sql.Conn, i QueueItem) (int64, error) {
	res, err := conn.ExecContext(ctx,
		`INSERT INTO v_queue_items (queue, title, payload, key, state, ready_at, attempts, parent_id, journey_id, added_by, added_at, changed_at)
		 VALUES (?, ?, ?, ?, 'waiting', ?, 0, ?, ?, ?, ?, ?)`,
		i.Queue, i.Title, i.Payload, nullString(i.Key), FormatTime(i.ReadyAt), nullID(i.ParentID), i.JourneyID,
		i.AddedBy, FormatTime(i.AddedAt), FormatTime(i.AddedAt))
	if err != nil {
		return 0, obs.E(obs.Internal, "insert queue item", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, obs.E(obs.Internal, "read queue item id", err)
	}
	if i.JourneyID == 0 {
		if _, err := conn.ExecContext(ctx, `UPDATE v_queue_items SET journey_id = id WHERE id = ?`, id); err != nil {
			return 0, obs.E(obs.Internal, "start queue item journey", err)
		}
	}
	return id, nil
}

// SaveQueueItem writes an item's changeable fields as i holds them.
func SaveQueueItem(ctx context.Context, conn *sql.Conn, i QueueItem) error {
	_, err := conn.ExecContext(ctx,
		`UPDATE v_queue_items SET state = ?, ready_at = ?, attempts = ?, taken_by = ?, taken_at = ?, lease_until = ?, progress = ?, progress_at = ?,
		 result = ?, reason = ?, finished_by = ?, finished_at = ?, issue_id = ?, changed_at = ? WHERE id = ?`,
		i.State, FormatTime(i.ReadyAt), i.Attempts, nullString(i.TakenBy), nullTime(i.TakenAt), nullTime(i.LeaseUntil), i.Progress, nullTime(i.ProgressAt),
		i.Result, i.Reason, nullString(i.FinishedBy), nullTime(i.FinishedAt), nullID(i.IssueID), FormatTime(i.ChangedAt), i.ID)
	if err != nil {
		return obs.E(obs.Internal, "save queue item", err)
	}
	return nil
}

// QueueItemByID finds an item; obs.NotFound when there is none, or it was
// pruned.
func QueueItemByID(ctx context.Context, conn *sql.Conn, id int64) (QueueItem, error) {
	i, err := scanQueueItem(conn.QueryRowContext(ctx, `SELECT `+queueItemCols+` FROM v_queue_items WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return QueueItem{}, obs.E(obs.NotFound, "no such queue item", nil)
	}
	if err != nil {
		return QueueItem{}, obs.E(obs.Internal, "read queue item", err)
	}
	return i, nil
}

// QueueItemByKey finds the item a key names in a queue; ok is false when
// none does.
func QueueItemByKey(ctx context.Context, conn *sql.Conn, queue, key string) (QueueItem, bool, error) {
	i, err := scanQueueItem(conn.QueryRowContext(ctx, `SELECT `+queueItemCols+` FROM v_queue_items WHERE queue = ? AND key = ?`, queue, key))
	if errors.Is(err, sql.ErrNoRows) {
		return QueueItem{}, false, nil
	}
	if err != nil {
		return QueueItem{}, false, obs.E(obs.Internal, "read queue item by key", err)
	}
	return i, true, nil
}

// LastQueueItemID is the highest item id ever given, 0 for none.
func LastQueueItemID(ctx context.Context, conn *sql.Conn) (int64, error) {
	var n sql.NullInt64
	if err := conn.QueryRowContext(ctx, `SELECT seq FROM sqlite_sequence WHERE name = 'v_queue_items'`).Scan(&n); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return 0, obs.E(obs.Internal, "read last queue item id", err)
	}
	return n.Int64, nil
}

// takeable is the items of queue ?1 a take at ?2 may hand out, with ?3
// the queue's attempts: waiting and ready, or taken with a lapsed lease
// and attempts to spare (one without is bound for the stuck pile). Both
// NextQueueItems and QueueTakeable select by it, so what a waiting take's
// read check notices is what the take hands over.
const takeable = `queue = ?1 AND (
	(state = 'waiting' AND ready_at <= ?2) OR (state = 'taken' AND lease_until <= ?2 AND attempts < ?3))`

// freesLater is the items of queue ?1 that become takeable after ?2: held
// under a live lease, or waiting for a later time. It is takeable's
// complement among the waiting and the taken, as effectiveState's 'taken'
// and 'later' are.
const freesLater = `queue = ?1 AND (
	(state = 'taken' AND lease_until > ?2) OR (state = 'waiting' AND ready_at > ?2))`

// NextQueueItems is up to n items a take at now may hand out, oldest
// ready first: see takeable. A lapsed item keeps its ready_at, so it comes
// back near the front.
func NextQueueItems(ctx context.Context, conn *sql.Conn, queue string, now time.Time, threshold, n int) ([]QueueItem, error) {
	return queueItems(ctx, conn,
		`SELECT `+queueItemCols+` FROM v_queue_items WHERE `+takeable+` ORDER BY ready_at, id LIMIT ?4`,
		queue, FormatTime(now), threshold, n)
}

// QueueTakeable reports whether a take at now would hand out anything
// (NextQueueItems would find an item), and otherwise the soonest moment
// something may: a live lease ending or a later item coming ready, zero
// when nothing will. It settles nothing: a lapsed lease is only noticed,
// so it runs on a read-only connection.
func QueueTakeable(ctx context.Context, conn *sql.Conn, queue string, now time.Time, threshold int) (bool, time.Time, error) {
	var ready bool
	var soonest sql.NullString
	err := conn.QueryRowContext(ctx,
		`SELECT EXISTS (SELECT 1 FROM v_queue_items WHERE `+takeable+`),
			(SELECT min(CASE WHEN state = 'taken' THEN lease_until ELSE ready_at END) FROM v_queue_items WHERE `+freesLater+`)`,
		queue, FormatTime(now), threshold).Scan(&ready, &soonest)
	if err != nil {
		return false, time.Time{}, obs.E(obs.Internal, "check for takeable queue items", err)
	}
	if ready {
		return true, time.Time{}, nil
	}
	at, err := parseNullTime(soonest)
	return false, at, err
}

// LapsedQueueItems is the items of a queue whose leases have passed at
// now and are still written taken: what the next write settles.
func LapsedQueueItems(ctx context.Context, conn *sql.Conn, queue string, now time.Time, limit int) ([]QueueItem, error) {
	return queueItems(ctx, conn,
		`SELECT `+queueItemCols+` FROM v_queue_items WHERE queue = ? AND state = 'taken' AND lease_until <= ? ORDER BY lease_until, id LIMIT ?`,
		queue, FormatTime(now), limit)
}

// QueueItemFilter narrows QueueItemsIn.
type QueueItemFilter struct {
	Queue string
	// States is effective states (work's, Later among them); empty is all.
	States  []string
	By      string // taken_by, for "what I hold"
	Before  int64  // ids below this, for paging; 0 is from the newest
	Limit   int
	Oldest  bool // oldest first, as a take sees them
	Journey int64
	// WithLapsed adds, to States, the items waiting because a taker's
	// lease lapsed: a list of what is taken tells those apart, not leaves
	// them out, or a bot reads a lapsed item as still held.
	WithLapsed bool
}

// QueueItemsIn lists items, with their effective state at now as State.
func QueueItemsIn(ctx context.Context, conn *sql.Conn, f QueueItemFilter, now time.Time) ([]QueueItem, error) {
	var where []string
	args := []any{FormatTime(now)}
	add := func(cond string, v ...any) { where = append(where, cond); args = append(args, v...) }
	if f.Queue != "" {
		add("i.queue = ?", f.Queue)
	}
	if f.By != "" {
		add("i.taken_by = ?", f.By)
	}
	if f.Journey != 0 {
		add("i.journey_id = ?", f.Journey)
	}
	if f.Before != 0 {
		add("i.id < ?", f.Before)
	}
	if len(f.States) > 0 {
		marks := strings.TrimSuffix(strings.Repeat("?, ", len(f.States)), ", ")
		vals := make([]any, len(f.States))
		for k, s := range f.States {
			vals[k] = s
		}
		cond := "(" + effectiveState + ") IN (" + marks + ")"
		if f.WithLapsed {
			cond = "(" + cond + " OR ((" + effectiveState + ") = 'waiting' AND i.taken_by != ''))"
		}
		add(cond, vals...)
	}
	q := `SELECT ` + prefixed("i.", queueItemCols) + `, ` + effectiveState + ` FROM v_queue_items i JOIN v_queues q ON q.name = i.queue`
	if len(where) > 0 {
		q += " WHERE " + strings.Join(where, " AND ")
	}
	if f.Oldest {
		q += " ORDER BY i.ready_at, i.id"
	} else {
		q += " ORDER BY i.id DESC"
	}
	if f.Limit > 0 {
		q += " LIMIT ?"
		args = append(args, f.Limit)
	}
	// ?1 in effectiveState is the moment; the other marks are numbered
	// after it, in order.
	rows, err := conn.QueryContext(ctx, numbered(q), args...)
	if err != nil {
		return nil, obs.E(obs.Internal, "list queue items", err)
	}
	defer rows.Close()
	var out []QueueItem
	for rows.Next() {
		var eff string
		i, err := scanQueueItem(scanTail{rows, &eff})
		if err != nil {
			return nil, obs.E(obs.Internal, "scan queue item", err)
		}
		i.State = eff
		out = append(out, i)
	}
	if err := rows.Err(); err != nil {
		return nil, obs.E(obs.Internal, "list queue items", err)
	}
	return out, nil
}

// HeldQueueItems is the items a principal holds under a lease, live or
// lapsed, in every queue: what eviction releases and the plate shows.
func HeldQueueItems(ctx context.Context, conn *sql.Conn, principal string) ([]QueueItem, error) {
	return queueItems(ctx, conn, `SELECT `+queueItemCols+` FROM v_queue_items WHERE state = 'taken' AND taken_by = ? ORDER BY queue, id`, principal)
}

func queueItems(ctx context.Context, conn *sql.Conn, q string, args ...any) ([]QueueItem, error) {
	rows, err := conn.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, obs.E(obs.Internal, "list queue items", err)
	}
	defer rows.Close()
	var out []QueueItem
	for rows.Next() {
		i, err := scanQueueItem(rows)
		if err != nil {
			return nil, obs.E(obs.Internal, "scan queue item", err)
		}
		out = append(out, i)
	}
	if err := rows.Err(); err != nil {
		return nil, obs.E(obs.Internal, "list queue items", err)
	}
	return out, nil
}

// scanTail scans the item's columns and one more after them.
type scanTail struct {
	rows *sql.Rows
	tail *string
}

func (s scanTail) Scan(dst ...any) error { return s.rows.Scan(append(dst, s.tail)...) }

// numbered turns each bare ? into ?2, ?3, … so they follow ?1.
func numbered(q string) string {
	var b strings.Builder
	n := 2
	for k := 0; k < len(q); k++ {
		if q[k] == '?' && (k+1 == len(q) || q[k+1] < '0' || q[k+1] > '9') {
			b.WriteString("?")
			b.WriteString(strconv.Itoa(n))
			n++
			continue
		}
		b.WriteByte(q[k])
	}
	return b.String()
}
