package queue

import (
	"context"
	"fmt"

	"github.com/rafritts/veratheon-tyrant/internal/limits"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/work"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// settle records the lapses reads have been computing: every item of the
// queue still written taken whose lease has passed goes back to waiting,
// or to the stuck pile once it has been taken attempts times. The lapse is
// dated at the lease's end, so the record is the same whenever it is
// made. It runs at the start of every write on the queue; a write that
// then changes nothing rolls it back with everything else, which is safe
// because reads compute the same state.
func settle(ctx context.Context, tx *workspace.Tx, q store.Queue) (int, error) {
	lapsed, err := store.LapsedQueueItems(ctx, tx.Conn, q.Name, tx.Now, limits.PrunePerWrite)
	if err != nil {
		return 0, err
	}
	for _, it := range lapsed {
		if err := lapse(ctx, tx, q, &it); err != nil {
			return 0, err
		}
	}
	return len(lapsed), nil
}

// lapse records one lapsed lease on it, in place.
func lapse(ctx context.Context, tx *workspace.Tx, q store.Queue, it *store.QueueItem) error {
	at := it.LeaseUntil
	it.State = work.AfterLapse(it.Attempts, q.Attempts)
	it.ChangedAt = at
	note := ""
	if it.State == work.Stuck {
		it.FinishedAt = at
		it.Reason = fmt.Sprintf("the lease lapsed on attempt %d of %d", it.Attempts, q.Attempts)
		note = it.Reason
	}
	// taken_by stays: the bot whose lease lapsed may still finish the
	// item until another takes it.
	if err := store.SaveQueueItem(ctx, tx.Conn, *it); err != nil {
		return err
	}
	if err := store.AddQueueEvent(ctx, tx.Conn, store.QueueEvent{ItemID: it.ID, JourneyID: it.JourneyID, Queue: q.Name, At: at,
		Principal: it.TakenBy, Event: store.ItemLapsed, Attempt: it.Attempts}); err != nil {
		return err
	}
	if it.State == work.Stuck {
		return store.AddQueueEvent(ctx, tx.Conn, store.QueueEvent{ItemID: it.ID, JourneyID: it.JourneyID, Queue: q.Name, At: at,
			Event: store.ItemStuck, Note: note, Attempt: it.Attempts})
	}
	return nil
}

// settleItem records a lapse on one item an op is about to act on, if its
// lease has passed, so the op starts from the item as it stands.
func settleItem(ctx context.Context, tx *workspace.Tx, q store.Queue, it *store.QueueItem) error {
	if !work.Lapsed(itemOf(*it), tx.Now) {
		return nil
	}
	return lapse(ctx, tx, q, it)
}
