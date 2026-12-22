package queue

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/grants"
	"github.com/rafritts/veratheon-tyrant/internal/limits"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/work"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

var dropOp = verb.Op{
	Name:          "drop",
	NotForSupport: true,
	Summary:       "Drop items that should not be done: each is finished as dropped, kept for the record and pruned like done items. Needs manage on the queue, or that you added it and nobody has taken it. why= is required.",
	Args: []verb.Arg{
		{Name: "id", Type: verb.String, Summary: "The item: 482 or i482.", Example: "455"},
		{Name: "items", Type: verb.List, Summary: "Several: [455, 456], up to 100, all or none; the undo of a queue op=add of many."},
	},
	Mutates: true,
	Example: []string{"id", "455", "why", "added by mistake"},
	Build: func(args verb.Args) (verb.Work, error) {
		ids, err := dropIDs(args)
		if err != nil {
			return verb.Work{}, err
		}
		return verb.Work{Target: "queues/", Run: func(ctx context.Context, tx *workspace.Tx) (answer.Answer, error) {
			why, err := needWhy(tx)
			if err != nil {
				return answer.Answer{}, err
			}
			return Drop(ctx, tx, ids, why)
		}}, nil
	},
}

// dropIDs reads id= or items=[…]: as many as one add adds, so a mistaken
// add of many is taken back in one call.
func dropIDs(args verb.Args) ([]int64, error) {
	list, err := args.List("items")
	if err != nil {
		return nil, err
	}
	if len(list) == 0 {
		if !args.Has("id") {
			return nil, obs.E(obs.BadRequest, "argument id is required (or items=[…]): the item to drop", nil)
		}
		id, err := idArg(args)
		if err != nil {
			return nil, err
		}
		return []int64{id}, nil
	}
	if args.Has("id") {
		return nil, obs.E(obs.BadRequest, "argument items is sent instead of id, not with it", nil)
	}
	if len(list) > limits.ItemsPerAdd {
		return nil, obs.Ef(obs.TooLarge, nil, "argument items holds more than %d items", limits.ItemsPerAdd)
	}
	var out []int64
	seen := map[int64]bool{}
	for k, v := range list {
		id, err := idOf(v)
		if err != nil {
			return nil, obs.Ef(obs.BadRequest, nil, "argument items item %d must be an item such as 482", k+1)
		}
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out, nil
}

// dropped is what dropping one item did.
type dropped struct {
	s        *session
	id       int64
	changed  string
	standing string
	already  bool
}

// Drop finishes items as dropped, all or none.
func Drop(ctx context.Context, tx *workspace.Tx, ids []int64, why string) (answer.Answer, error) {
	var done []dropped
	for _, id := range ids {
		d, ans, err := dropOne(ctx, tx, id, why)
		if err != nil {
			return answer.Answer{}, err
		}
		if ans != nil {
			if len(ids) > 1 && ans.Refusal != nil {
				ans.Refusal.Why = Short(id) + ": " + strings.TrimSuffix(ans.Refusal.Why, " Nothing was changed.") + " Nothing was dropped."
			}
			return *ans, nil
		}
		done = append(done, d)
	}
	var shorts, changed, standing []string
	for _, d := range done {
		if d.already {
			continue
		}
		shorts = append(shorts, Short(d.id))
		changed = append(changed, d.changed)
		standing = append(standing, d.standing)
	}
	if len(shorts) == 0 {
		tx.Unchanged()
		body := fmt.Sprintf("%s is already dropped; nothing was changed, and nothing was written.", Short(ids[0]))
		if len(ids) > 1 {
			body = fmt.Sprintf("All %d items are already dropped; nothing was changed, and nothing was written.", len(ids))
		}
		return touched(answer.Answer{Body: body}, nil, Touched{Queue: done[0].s.q.Name, Items: ids})
	}
	s := done[0].s
	w, err := s.where(ctx)
	if err != nil {
		return answer.Answer{}, err
	}
	var checks answer.Checks
	checks.Add("standing", strings.Join(dedupe(standing), "; "))
	if n := len(done) - len(shorts); n > 0 {
		checks.Add("already dropped", fmt.Sprint(n))
	}
	st := &answer.Status{Did: "queue drop  " + strings.Join(shorts, ", "), Where: w, Changed: strings.Join(changed, " · "), Checked: checks}
	if s.manages() {
		undo := answer.C("queue", "requeue", "id", ID(done[0].id), "why", "…")
		st.Undo = &undo
		if len(shorts) > 1 {
			st.UndoNote = "one queue op=requeue for each item"
		}
	} else {
		st.NoUndo = "final for you: only " + s.managers(ctx) + " can requeue it; add it again with a new key if it was dropped by mistake"
	}
	return touched(finish(tx, answer.Answer{Status: st, Next: []answer.Call{answer.C("queue", "list")}}), nil, Touched{Queue: s.q.Name, Items: ids})
}

// dropOne drops one item, or says why it may not.
func dropOne(ctx context.Context, tx *workspace.Tx, id int64, why string) (dropped, *answer.Answer, error) {
	s, it, ref, err := loadItem(ctx, tx, id, grants.Read)
	if err != nil || ref != nil {
		return dropped{}, &answer.Answer{Refusal: ref}, err
	}
	d := dropped{s: s, id: id}
	if err := settleItem(ctx, tx, s.q, &it); err != nil {
		return d, nil, err
	}
	if d.standing, err = s.ownAdd(ctx, it); err != nil {
		return d, nil, err
	}
	if d.standing == "" {
		var ref *answer.Refusal
		d.standing, ref, err = s.mayManage(ctx, "Dropping "+Short(id)+", which you did not add or which has been taken,")
		if err != nil || ref != nil {
			return d, &answer.Answer{Refusal: ref}, err
		}
	}
	if !work.Open(it.State) {
		if it.State == work.Dropped {
			d.already = true
			return d, nil, nil
		}
		fix := answer.C("queue", "requeue", "id", ID(id), "why", "…")
		return d, &answer.Answer{Refusal: &answer.Refusal{Code: obs.Conflict, Fix: &fix,
			Why: fmt.Sprintf("%s is done; a done item is not dropped. Requeue it first if it must be undone. Nothing was changed.", Short(id))}}, nil
	}
	was, holder := it.State, it.TakenBy
	it.State, it.TakenBy, it.LeaseUntil, it.Reason = work.Dropped, "", time.Time{}, why
	it.FinishedBy, it.FinishedAt, it.ChangedAt = tx.Caller.ID, tx.Now, tx.Now
	if err := store.SaveQueueItem(ctx, tx.Conn, it); err != nil {
		return d, nil, err
	}
	if err := store.AddQueueEvent(ctx, tx.Conn, store.QueueEvent{ItemID: it.ID, JourneyID: it.JourneyID, Queue: it.Queue, At: tx.Now,
		Principal: tx.Caller.ID, Event: store.ItemDropped, Note: why, Attempt: it.Attempts, Why: tx.Why, RequestID: tx.RequestID}); err != nil {
		return d, nil, err
	}
	d.changed = fmt.Sprintf("%s %s → dropped: %s", Short(id), was, quote(why, 80))
	if was == work.Taken && holder != "" {
		d.changed += " · " + s.people.Who(tx, holder) + " held it; a finish from them is refused"
	}
	return d, nil, nil
}
