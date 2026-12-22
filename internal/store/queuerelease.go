package store

import (
	"context"
	"database/sql"
	"time"
)

// ReleaseQueueItems puts back to waiting every item the principal holds,
// at the back of the line, with a released event on each saying why, and
// returns them. An evicted bot can finish nothing, so its items should
// not wait out their leases. The attempt it used stays counted. An item
// whose lease already lapsed on its last attempt is left to settle onto
// the stuck pile, as it would have.
func ReleaseQueueItems(ctx context.Context, conn *sql.Conn, principal, by, why string, now time.Time) ([]QueueItem, error) {
	held, err := queueItems(ctx, conn, `SELECT `+prefixed("i.", queueItemCols)+` FROM v_queue_items i JOIN v_queues q ON q.name = i.queue
		WHERE i.state = 'taken' AND i.taken_by = ? AND NOT (i.lease_until <= ? AND i.attempts >= q.attempts) ORDER BY i.id`, principal, FormatTime(now))
	if err != nil {
		return nil, err
	}
	for k := range held {
		it := &held[k]
		holder := it.TakenBy
		it.State, it.TakenBy, it.LeaseUntil, it.ReadyAt, it.ChangedAt = "waiting", "", time.Time{}, now, now
		if err := SaveQueueItem(ctx, conn, *it); err != nil {
			return nil, err
		}
		if err := AddQueueEvent(ctx, conn, QueueEvent{ItemID: it.ID, JourneyID: it.JourneyID, Queue: it.Queue, At: now, Principal: by, Holder: holder,
			Event: ItemReleased, Note: why, Attempt: it.Attempts}); err != nil {
			return nil, err
		}
	}
	return held, nil
}
