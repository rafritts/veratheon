package queue

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/grants"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/work"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// failReceipt is the status block of a fail. Its undo line says what
// truly brings each item back: a waiting item goes to the queue's next
// taker, and a stuck one only to a manager's requeue.
func failReceipt(ctx context.Context, tx *workspace.Tx, done []failedItem) (answer.Answer, error) {
	first := done[0]
	var ids, states, changes, waiting, stuck []string
	queues := map[string]*session{}
	var order []string
	for _, d := range done {
		ids = append(ids, Short(d.it.ID))
		states = append(states, d.it.State)
		c := d.changed
		// As a finish repeats its result.
		if len(done) == 1 {
			c += ", reason " + quote(d.it.Reason, 80)
		}
		changes = append(changes, c+d.then)
		if queues[d.it.Queue] == nil {
			queues[d.it.Queue] = d.s
			order = append(order, d.it.Queue)
		}
		if d.it.State == work.Stuck {
			stuck = append(stuck, d.it.Queue+"\x00"+ID(d.it.ID))
		} else {
			waiting = append(waiting, d.it.Queue)
		}
	}
	w, err := first.s.where(ctx)
	if err != nil {
		return answer.Answer{}, err
	}
	var checks answer.Checks
	checks.Add("standing", first.standing)
	// Attempts shown on an item set aside made a bot wonder
	// whether it would come back; once stuck they no longer count.
	if len(done) == 1 && !first.setAside {
		checks.Add("attempts", fmt.Sprintf("%d of %d used", first.it.Attempts, first.s.q.Attempts))
	}
	var undo []string
	if len(waiting) > 0 {
		undo = append(undo, "a waiting item is no longer yours: it goes to the next bot that takes from "+strings.Join(dedupe(waiting), ", ")+", which may be you")
	}
	if len(stuck) > 0 {
		var calls []string
		for _, k := range stuck {
			q, id, _ := strings.Cut(k, "\x00")
			s := queues[q]
			calls = append(calls, fmt.Sprintf("queue op=requeue id=%s why=… (manage on %s: %s)", id, s.q.Folder(), s.managers(ctx)))
		}
		// Bots asked what happens once the cause is fixed: it
		// stays stuck until one of the managers named requeues it.
		undo = append(undo, "a stuck item does not come back by itself: only a manager returns it, once the cause is fixed, with "+strings.Join(dedupe(calls), "; "))
	}
	st := &answer.Status{Did: fmt.Sprintf("queue fail  %s  (%s)", strings.Join(ids, ", "), strings.Join(dedupe(states), ", ")),
		Where: w, Changed: strings.Join(changes, " · "), Checked: checks, NoUndo: strings.Join(undo, "; ")}
	var next []answer.Call
	for _, q := range order {
		next = append(next, answer.C("queue", "take", "queue", q, "request_id", "<new>"))
	}
	var known []int64
	for _, d := range done {
		ids, err := reported(ctx, tx, d.it)
		if err != nil {
			return answer.Answer{}, err
		}
		for _, id := range ids {
			if !slices.Contains(known, id) {
				known = append(known, id)
			}
		}
	}
	switch {
	case len(known) > 0 && !tx.May(grants.Read, grants.Folder(store.FolderIssue)):
		// Counted, never named: a bot with no Grant to read issues/ is
		// not shown their numbers, and has no comment to add there.
		checks.Add("issues", hiddenIssuesLine(len(known)))
	case len(known) > 0:
		checks.Add("issues", reportedLine(known, first.s.q.Description))
		next = append(next, answer.C("issue", "comment", "id", fmt.Sprint(known[0]), "body", "…"))
	default:
		checks.Add("issues", "none open concerns these items")
		for _, d := range done {
			if d.it.State == work.Stuck {
				next = append(next, answer.C("issue", "open", "from", Ref(d.it.Queue, d.it.ID), "title", "…"))
				break
			}
		}
	}
	st.Checked = checks
	return finish(tx, answer.Answer{Status: st, Next: next}), nil
}

func dedupe(xs []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, x := range xs {
		if !seen[x] {
			seen[x] = true
			out = append(out, x)
		}
	}
	return out
}
