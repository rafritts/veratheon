package queue

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/grants"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// A vetter sent a lead's row id as an item id: finish id=14 reached item
// 14 of outreach and was refused "Taking from queue outreach needs write",
// which reads as a Grant gap (trial 19). When the caller never took the
// item and takes from some other queue, the refusal says the id named an
// item, not a row, and names the item it holds that references that row.

// rowIDMixup rewrites a missing-write refusal on it into what happened,
// or leaves ref as it is when it really is a Grant gap: the caller took
// the item once, or may take from no other queue.
func rowIDMixup(ctx context.Context, tx *workspace.Tx, it store.QueueItem, ref *answer.Refusal) (*answer.Refusal, error) {
	if ref == nil || ref.Code != obs.NoWriteGrant {
		return ref, nil
	}
	took, err := tookOnce(ctx, tx, it.ID)
	if err != nil || took {
		return ref, err
	}
	qs, err := store.Queues(ctx, tx.Conn)
	if err != nil {
		return nil, err
	}
	takesElsewhere := false
	for _, q := range qs {
		if q.RemovedAt.IsZero() && q.Name != it.Queue && tx.May(grants.Write, folder(q.Name)) {
			takesElsewhere = true
			break
		}
	}
	if !takesElsewhere {
		return ref, nil
	}
	n := strconv.FormatInt(it.ID, 10)
	why := fmt.Sprintf("id %s is item %s in queue %s (not row #%s in a table); item ids are not row ids. You do not take from queue %s.",
		n, Short(it.ID), it.Queue, n, it.Queue)
	fix := answer.C("queue", "list")
	likely, err := heldReferencing(ctx, tx, n)
	if err != nil {
		return nil, err
	}
	if likely != nil {
		why += fmt.Sprintf(" You hold %s in queue %s, which references %s: send id=%s if that is the item you meant.",
			Short(likely.ID), likely.Queue, likely.row, ID(likely.ID))
		fix = answer.C("queue", "read", "id", ID(likely.ID))
	}
	why += " Nothing was changed."
	return &answer.Refusal{Code: obs.NoWriteGrant, Why: why, Fix: &fix}, nil
}

func tookOnce(ctx context.Context, tx *workspace.Tx, id int64) (bool, error) {
	evs, err := store.ItemEvents(ctx, tx.Conn, id)
	if err != nil {
		return false, err
	}
	for _, e := range evs {
		if e.Event == store.ItemTaken && e.Principal == tx.Caller.ID {
			return true, nil
		}
	}
	return false, nil
}

type heldItem struct {
	store.QueueItem
	row string // "#sales_leads/14"
}

// heldReferencing is the first item the caller holds whose payload
// references row rowID of some table, or whose key is that row.
func heldReferencing(ctx context.Context, tx *workspace.Tx, rowID string) (*heldItem, error) {
	held, err := store.HeldQueueItems(ctx, tx.Conn, tx.Caller.ID)
	if err != nil {
		return nil, err
	}
	for _, it := range held {
		rs, err := store.WorkRefsFrom(ctx, tx.Conn, "item", it.ID)
		if err != nil {
			return nil, err
		}
		for _, r := range rs {
			if r.ToKind == "row" && strings.HasSuffix(r.ToKey, "/"+rowID) {
				return &heldItem{it, "#" + r.ToKey}, nil
			}
		}
		if strings.HasSuffix(it.Key, "/"+rowID) {
			return &heldItem{it, "#" + it.Key}, nil
		}
	}
	return nil, nil
}
