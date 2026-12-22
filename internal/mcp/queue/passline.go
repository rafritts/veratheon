package queue

import (
	"context"
	"slices"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/grants"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// routes are where taken items may go with pass=: on to any queue the
// caller can add to, and back to the queue each came from, which the adders
// Rule never stops. A closer did not see that it could send a thin lead
// back, and once it could not add to vetting it could not see the way back
// at all. The finish call beside them carried a pass for each item,
// alternating, which copied as it was would have misrouted real work, so
// the call carries no decision and the routes say how to make one.
type routes struct{ on, back []string }

func passRoutes(ctx context.Context, tx *workspace.Tx, taken []store.QueueItem, from string) (routes, error) {
	all, err := store.Queues(ctx, tx.Conn)
	if err != nil {
		return routes{}, err
	}
	adders, err := addersRules(ctx, tx)
	if err != nil {
		return routes{}, err
	}
	var back []string
	for _, it := range taken {
		if it.ParentID == 0 {
			continue
		}
		p, err := store.QueueItemByID(ctx, tx.Conn, it.ParentID)
		if err != nil {
			continue // pruned: nothing to send it back to by name
		}
		if !slices.Contains(back, p.Queue) {
			back = append(back, p.Queue)
		}
	}
	var on []string
	for _, q := range all {
		t := folder(q.Name)
		if strings.EqualFold(q.Name, from) || slices.Contains(back, q.Name) || !tx.May(grants.Read, t) {
			continue
		}
		if r := adders[q.Name]; r != nil && !names(r, tx.Caller) && !tx.May(grants.Write, t) &&
			tx.Caller.Rank != store.RankLibrarian && tx.Caller.Rank != store.RankHuman {
			continue
		}
		on = append(on, q.Name)
	}
	return routes{on: on, back: back}, nil
}

// passHow is how a finish passes items on: for one item, or for several.
func passHow(n int) string {
	if n > 1 {
		return `add "pass":"<queue>" to an item in items=, or pass= beside items= for all`
	}
	return "add pass=<queue>"
}

// whole is the routes as one line saying how to use them; "" when there
// are none.
func (r routes) whole(how string) string {
	if len(r.on) == 0 && len(r.back) == 0 {
		return ""
	}
	var parts []string
	if len(r.on) > 0 {
		parts = append(parts, "to pass on, "+how+": "+clipList(r.on))
	}
	if len(r.back) > 0 {
		parts = append(parts, "to send back where it came from: "+strings.Join(r.back, ", "))
	}
	if len(r.on) == 0 {
		parts[0] = "to send back where it came from, " + how + ": " + strings.Join(r.back, ", ")
	}
	return strings.Join(parts, "; ") + ". payload= beside pass= gives the new item its own; with no pass it is finished here."
}

// short is the routes on a take whose caller was shown how to pass on:
// still where, since that is this take's, without the how.
func (r routes) short() string {
	var parts []string
	if len(r.on) > 0 {
		parts = append(parts, "pass=<queue> sends an item on: "+clipList(r.on))
	}
	if len(r.back) > 0 {
		parts = append(parts, "back where it came from: "+strings.Join(r.back, ", "))
	}
	return strings.Join(parts, " · ")
}
