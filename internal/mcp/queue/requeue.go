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

var requeueOp = verb.Op{
	Name:          "requeue",
	NotForSupport: true,
	Summary:       "Put an item back to waiting, with its attempts starting again: from the stuck pile, done, dropped, or out of another bot's hands. Needs manage on the queue. why= is required.",
	Args: []verb.Arg{
		{Name: "id", Type: verb.String, Required: true, Summary: "The item: 482 or i482.", Example: "431"},
	},
	Mutates: true,
	Build: func(args verb.Args) (verb.Work, error) {
		id, err := idArg(args)
		if err != nil {
			return verb.Work{}, err
		}
		return verb.Work{Target: "queues/", Run: func(ctx context.Context, tx *workspace.Tx) (answer.Answer, error) {
			why, err := needWhy(tx)
			if err != nil {
				return answer.Answer{}, err
			}
			return Requeue(ctx, tx, id, why)
		}}, nil
	},
}

// needWhy is the why= a manager's change to an item must carry: the
// universal argument, kept on the item's journey for the next taker.
func needWhy(tx *workspace.Tx) (string, error) {
	why := strings.TrimSpace(tx.Why)
	if why == "" {
		return "", obs.E(obs.BadRequest, "argument why is required: say why, for the item's journey", nil)
	}
	return text("why", why, limits.ItemNoteBytes, false)
}

// Requeue puts an item back to waiting at the back of the line, its
// attempts at 0.
func Requeue(ctx context.Context, tx *workspace.Tx, id int64, why string) (answer.Answer, error) {
	s, it, ref, err := loadItem(ctx, tx, id, grants.Read)
	if err != nil || ref != nil {
		return answer.Answer{Refusal: ref}, err
	}
	standing, ref, err := s.mayManage(ctx, "Requeueing "+Short(id))
	if err != nil || ref != nil {
		return answer.Answer{Refusal: ref}, err
	}
	if err := settleItem(ctx, tx, s.q, &it); err != nil {
		return answer.Answer{}, err
	}
	if it.State == work.Waiting && it.Attempts == 0 {
		tx.Unchanged()
		return touched(answer.Answer{Body: fmt.Sprintf("%s is already waiting with no attempts; nothing was changed, and nothing was written.", Short(id)),
			Next: []answer.Call{answer.C("queue", "read", "id", ID(id))}}, nil, Touched{Queue: s.q.Name, Items: []int64{id}})
	}
	was, holder := it.State, it.TakenBy
	it.State, it.Attempts, it.TakenBy, it.TakenAt, it.LeaseUntil = work.Waiting, 0, "", time.Time{}, time.Time{}
	it.FinishedBy, it.FinishedAt, it.Reason, it.ReadyAt, it.ChangedAt = "", time.Time{}, "", tx.Now, tx.Now
	if err := store.SaveQueueItem(ctx, tx.Conn, it); err != nil {
		return answer.Answer{}, err
	}
	if err := store.AddQueueEvent(ctx, tx.Conn, store.QueueEvent{ItemID: it.ID, JourneyID: it.JourneyID, Queue: it.Queue, At: tx.Now,
		Principal: tx.Caller.ID, Event: store.ItemRequeued, Note: why, Why: tx.Why, RequestID: tx.RequestID}); err != nil {
		return answer.Answer{}, err
	}
	w, err := s.where(ctx)
	if err != nil {
		return answer.Answer{}, err
	}
	changed := fmt.Sprintf("%s %s → waiting at the back of the line, attempts start again", Short(id), was)
	if was == work.Taken && holder != "" {
		changed += " · " + s.people.Who(tx, holder) + " no longer holds it, and a finish from them is refused as lease_lost"
	}
	var checks answer.Checks
	checks.Add("standing", standing)
	st := &answer.Status{Did: "queue requeue  " + Short(id), Where: w, Changed: changed, Checked: checks,
		NoUndo: "the earlier state is kept on the item's journey (queue op=read id=" + ID(id) + "); drop it with queue op=drop if it should not be done"}
	return touched(finish(tx, answer.Answer{Status: st, Next: []answer.Call{answer.C("queue", "read", "queue", s.q.Name, "state", "stuck")}}), nil,
		Touched{Queue: s.q.Name, Items: []int64{id}})
}

// ownAdd is the standing to drop an item without manage: the caller added
// it, it waits, and nobody has ever taken it, so dropping it takes back
// the caller's own mistaken add. "" when that is not so.
func (s *session) ownAdd(ctx context.Context, it store.QueueItem) (string, error) {
	if it.AddedBy != s.tx.Caller.ID || it.State != work.Waiting || it.Attempts != 0 {
		return "", nil
	}
	evs, err := store.ItemEvents(ctx, s.tx.Conn, it.ID)
	if err != nil {
		return "", err
	}
	for _, e := range evs {
		if e.Event == store.ItemTaken {
			return "", nil
		}
	}
	s.tx.Via("adder")
	return "you added it and nobody has taken it", nil
}
