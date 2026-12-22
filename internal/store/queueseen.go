package store

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

// Seen is what a take last showed a principal whole of a queue: when, and
// a digest of the text (what done means, how to pass on, the lease).
type Seen struct {
	At   time.Time // zero if never
	Hash string
}

// QueueSeen is what a take last showed the principal whole of the queue.
func QueueSeen(ctx context.Context, conn *sql.Conn, queue, principal string) (Seen, error) {
	var at, hash string
	err := conn.QueryRowContext(ctx, `SELECT seen_at, take_hash FROM v_queue_seen WHERE queue = ? AND principal_id = ?`, queue, principal).Scan(&at, &hash)
	if errors.Is(err, sql.ErrNoRows) {
		return Seen{}, nil
	}
	if err != nil {
		return Seen{}, obs.E(obs.Internal, "read queue seen", err)
	}
	t, err := ParseTime(at)
	return Seen{At: t, Hash: hash}, err
}

// SetQueueSeen records that a take showed the principal the queue's
// unchanging text whole.
func SetQueueSeen(ctx context.Context, conn *sql.Conn, queue, principal string, s Seen) error {
	if _, err := conn.ExecContext(ctx,
		`INSERT INTO v_queue_seen (queue, principal_id, seen_at, take_hash) VALUES (?, ?, ?, ?)
		 ON CONFLICT (queue, principal_id) DO UPDATE SET seen_at = excluded.seen_at, take_hash = excluded.take_hash`,
		queue, principal, FormatTime(s.At), s.Hash); err != nil {
		return obs.E(obs.Internal, "save queue seen", err)
	}
	return nil
}
