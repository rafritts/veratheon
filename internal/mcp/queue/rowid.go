package queue

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/rafritts/veratheon/internal/mcp/answer"
	"github.com/rafritts/veratheon/internal/obs"
	"github.com/rafritts/veratheon/internal/store"
	"github.com/rafritts/veratheon/internal/workspace"
)

// Sending a table row id as an item id (finish id=14 when holding i15
// referencing #general_leads/14) lands on an unheld item i14. When the
// caller never took that item and holds another item referencing row 14,
// the refusal says the id named an item, not a row, and names the held item.

// rowIDMixup rewrites a conflict refusal on an unheld item when the caller
// holds an item referencing a row with the same numeric id.
func rowIDMixup(ctx context.Context, tx *workspace.Tx, it store.QueueItem, ref *answer.Refusal) (*answer.Refusal, error) {
	if ref == nil || ref.Code != obs.Conflict {
		return ref, nil
	}
	took, err := tookOnce(ctx, tx, it.ID)
	if err != nil || took {
		return ref, err
	}
	n := strconv.FormatInt(it.ID, 10)
	likely, err := heldReferencing(ctx, tx, n)
	if err != nil || likely == nil || likely.ID == it.ID {
		return ref, err
	}
	why := fmt.Sprintf("id %s is item %s in queue %s (not row #%s in a table); item ids are not row ids. "+
		"You hold %s in queue %s, which references %s: send id=%s if that is the item you meant. Nothing was changed.",
		n, Short(it.ID), it.Queue, n, Short(likely.ID), likely.Queue, likely.row, ID(likely.ID))
	fix := answer.C("queue", "read", "id", ID(likely.ID))
	return &answer.Refusal{Code: obs.Conflict, Why: why, Fix: &fix}, nil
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
	row string // "#general_leads/14"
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
