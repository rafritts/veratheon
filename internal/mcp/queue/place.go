package queue

import (
	"context"
	"fmt"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/limits"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/grantcheck"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/roster"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// newItem is an item to add, by hand or passed on from a finished one.
type newItem struct {
	Title, Payload, Key string
	NotBefore           later
}

// readNew reads one item's fields, from top-level arguments or from an
// object of a list (k counts from 0; -1 for top-level arguments).
func readNew(arg string, k int, m map[string]any) (newItem, error) {
	name := func(f string) string {
		if k < 0 {
			return f
		}
		return fmt.Sprintf("%s item %d: %s", arg, k+1, f)
	}
	get := func(f string) (string, error) {
		if k < 0 {
			return stringish(f, m[f])
		}
		return field(arg, k, m, f)
	}
	var in newItem
	var err error
	raw, err := get("payload")
	if err != nil {
		return in, err
	}
	if in.Payload, err = text(name("payload"), raw, limits.ItemPayloadBytes, false); err != nil {
		return in, err
	}
	if raw, err = get("title"); err != nil {
		return in, err
	}
	if in.Title, err = text(name("title"), strings.TrimSpace(raw), limits.ItemTitleBytes, true); err != nil {
		return in, err
	}
	if raw, err = get("key"); err != nil {
		return in, err
	}
	if in.Key, err = text(name("key"), strings.TrimSpace(raw), limits.ItemKeyBytes, true); err != nil {
		return in, err
	}
	if raw, err = get("not_before"); err != nil {
		return in, err
	}
	if raw != "" {
		if in.NotBefore, err = parseLater(name("not_before"), raw); err != nil {
			return in, err
		}
	}
	return in, nil
}

// placed is what putting one item in a queue did.
type placed struct {
	id    int64
	dup   *store.QueueItem // the item already holding the key; nothing new was made
	check verdict
}

// put adds one item to q, checked against q's Rules, unless its key is
// already there. parent is the finished item it is passed on from, or
// nil. A Rule it breaks without declare stops it: the verdict says so and
// nothing is written.
func put(ctx context.Context, tx *workspace.Tx, gate *grantcheck.Gate, q store.Queue, in newItem, parent *store.QueueItem, declare, op string) (placed, error) {
	if in.Key != "" {
		dup, found, err := store.QueueItemByKey(ctx, tx.Conn, q.Name, in.Key)
		if err != nil {
			return placed{}, err
		}
		if found {
			return placed{dup: &dup}, nil
		}
	}
	if err := checkLater("not_before", in.NotBefore, tx.Now); err != nil {
		return placed{}, err
	}
	last, err := store.LastQueueItemID(ctx, tx.Conn)
	if err != nil {
		return placed{}, err
	}
	v, err := checkItem(ctx, tx, gate, q.Name, last+1, in.Title, in.Payload, declare)
	if err != nil {
		return placed{}, err
	}
	if v.stops() {
		return placed{check: v}, nil
	}
	open, err := store.OpenQueueItems(ctx, tx.Conn, q.Name)
	if err != nil {
		return placed{}, err
	}
	if open >= limits.QueueOpenItems {
		return placed{}, obs.Ef(obs.TooLarge, nil, "queue holds %d open items, the most one queue holds", limits.QueueOpenItems)
	}
	ready := tx.Now
	if t := in.NotBefore.from(tx.Now); t.After(ready) {
		ready = t
	}
	it := store.QueueItem{Queue: q.Name, Title: in.Title, Payload: in.Payload, Key: in.Key, ReadyAt: ready, AddedBy: tx.Caller.ID, AddedAt: tx.Now}
	from := store.Flow{FromKind: store.FlowFromPrincipal, FromKey: tx.Caller.ID}
	if parent != nil {
		it.ParentID, it.JourneyID = parent.ID, parent.JourneyID
		from = store.Flow{FromKind: store.FlowFromQueue, FromKey: parent.Queue}
	}
	id, err := store.InsertQueueItem(ctx, tx.Conn, it)
	if err != nil {
		return placed{}, err
	}
	journey := it.JourneyID
	if journey == 0 {
		journey = id
	}
	if err := store.AddQueueEvent(ctx, tx.Conn, store.QueueEvent{ItemID: id, JourneyID: journey, Queue: q.Name, At: tx.Now,
		Principal: tx.Caller.ID, Event: store.ItemAdded, Why: tx.Why, RequestID: tx.RequestID}); err != nil {
		return placed{}, err
	}
	if err := store.AddFlow(ctx, tx.Conn, tx.Now, from.FromKind, from.FromKey, q.Name, 1); err != nil {
		return placed{}, err
	}
	if err := keepRefs(ctx, tx, id, v.refs); err != nil {
		return placed{}, err
	}
	if err := v.record(ctx, tx, op, id, q.Name); err != nil {
		return placed{}, err
	}
	if err := takeBack(ctx, tx, q.Name); err != nil {
		return placed{}, err
	}
	return placed{id: id, check: v}, nil
}

// dupLine says what already holds a key.
func dupLine(tx *workspace.Tx, people *roster.People, d store.QueueItem) string {
	s := fmt.Sprintf("key %s is %s", d.Key, Short(d.ID))
	switch d.State {
	case "done":
		s += fmt.Sprintf(" (done %s by %s)", answer.Ago(tx.Now, d.FinishedAt), people.Who(tx, d.FinishedBy))
	case "taken":
		s += fmt.Sprintf(" (taken by %s)", people.Who(tx, d.TakenBy))
	default:
		s += " (" + d.State + ")"
	}
	return s
}
