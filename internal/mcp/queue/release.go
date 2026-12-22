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

// Release undoes a take: the items wait again where they were in line,
// and the attempt the take counted is given back, so taking too many
// costs no item a try. Before it, a bot that took three and could do
// one had only fail, which counted an attempt against work it never
// started, or waiting out the lease, which held the others up.
var releaseOp = verb.Op{
	Name:          "release",
	NotForSupport: true,
	Summary:       "Give back items you took and have not started: they wait again in their place, with no attempt counted. No id: every item you hold, or with queue= every one you hold there. A manager may release another bot's item by id.",
	Args: []verb.Arg{
		{Name: "id", Type: verb.String, Summary: "The item: 482 or i482.", Example: "482"},
		{Name: "items", Type: verb.List, Summary: "Several items, up to 20: [482, 483]."},
		{Name: "note", Type: verb.String, Summary: "Why, at most 2000 bytes; the next taker sees it."},
		inQueueArg,
	},
	Mutates: true,
	Example: []string{"id", "482", "note", "took one too many"},
	Build: func(args verb.Args) (verb.Work, error) {
		var ids []int64
		if args.Has("id") || args.Has("items") {
			var err error
			if ids, err = idsArg(args); err != nil {
				return verb.Work{}, err
			}
		}
		s, err := args.String("note")
		if err != nil {
			return verb.Work{}, err
		}
		why, err := text("note", strings.TrimSpace(s), limits.ItemNoteBytes, false)
		if err != nil {
			return verb.Work{}, err
		}
		in, err := inQueue(args)
		if err != nil {
			return verb.Work{}, err
		}
		return verb.Work{Target: "queues/", Run: func(ctx context.Context, tx *workspace.Tx) (answer.Answer, error) {
			// No ids with queue= is that queue's items alone: refusing
			// because the bot also held items elsewhere read wrong.
			if len(ids) == 0 && in != "" {
				held, err := store.HeldQueueItems(ctx, tx.Conn, tx.Caller.ID)
				if err != nil {
					return answer.Answer{}, err
				}
				for _, it := range held {
					if strings.EqualFold(it.Queue, in) {
						ids = append(ids, it.ID)
					}
				}
				if len(ids) == 0 {
					tx.Unchanged()
					return answer.Answer{Body: fmt.Sprintf("queue release: you hold no items in queue %s. Nothing was changed.", in),
						Next: []answer.Call{answer.C("queue", "list", "mine", "true")}}, nil
				}
			}
			if ref, err := checkInQueue(ctx, tx, in, ids, "release"); err != nil || ref != nil {
				return answer.Answer{Refusal: ref}, err
			}
			return Release(ctx, tx, ids, why)
		}}, nil
	},
}

// Release puts items back to waiting with the take's attempt given back.
// No ids releases every item the caller holds. All or none.
func Release(ctx context.Context, tx *workspace.Tx, ids []int64, why string) (answer.Answer, error) {
	if len(ids) == 0 {
		held, err := store.HeldQueueItems(ctx, tx.Conn, tx.Caller.ID)
		if err != nil {
			return answer.Answer{}, err
		}
		for _, it := range held {
			ids = append(ids, it.ID)
		}
		if len(ids) == 0 {
			tx.Unchanged()
			return answer.Answer{Body: "queue release: you hold no items. Nothing was changed.", Next: []answer.Call{answer.C("queue", "list")}}, nil
		}
	}
	var lines, shorts []string
	var first *session
	var standing string
	for _, id := range ids {
		s, it, ref, err := loadItem(ctx, tx, id, grants.Write)
		if err != nil || ref != nil {
			return answer.Answer{Refusal: ref}, err
		}
		if err := settleItem(ctx, tx, s.q, &it); err != nil {
			return answer.Answer{}, err
		}
		if it.State != work.Taken {
			fix := answer.C("queue", "read", "id", ID(it.ID))
			return answer.Answer{Refusal: &answer.Refusal{Code: obs.Conflict, Fix: &fix,
				Why: fmt.Sprintf("%s is %s, not held under a lease, so there is nothing to release. Nothing was changed.", Short(it.ID), it.State)}}, nil
		}
		st, ref, err := s.mayAct(ctx, it, "release")
		if err != nil || ref != nil {
			return answer.Answer{Refusal: ref}, err
		}
		holder := it.TakenBy
		it.State, it.TakenBy, it.TakenAt, it.ChangedAt = work.Waiting, "", time.Time{}, tx.Now
		it.LeaseUntil, it.Progress, it.ProgressAt = time.Time{}, "", time.Time{}
		if it.Attempts > 0 {
			it.Attempts--
		}
		if err := store.SaveQueueItem(ctx, tx.Conn, it); err != nil {
			return answer.Answer{}, err
		}
		if err := store.AddQueueEvent(ctx, tx.Conn, store.QueueEvent{ItemID: it.ID, JourneyID: it.JourneyID, Queue: it.Queue, At: tx.Now,
			Principal: tx.Caller.ID, Holder: holder, Event: store.ItemReleased, Note: why, Attempt: it.Attempts, Why: tx.Why, RequestID: tx.RequestID}); err != nil {
			return answer.Answer{}, err
		}
		l := fmt.Sprintf("%s taken → waiting in %s, attempt %d of %d", Short(it.ID), it.Queue, it.Attempts, s.q.Attempts)
		if holder != tx.Caller.ID {
			l += ", held by " + s.people.Who(tx, holder) + " until now"
		}
		lines, shorts = append(lines, l), append(shorts, Short(it.ID))
		if first == nil {
			first, standing = s, st
		}
	}
	w, err := first.where(ctx)
	if err != nil {
		return answer.Answer{}, err
	}
	var checks answer.Checks
	checks.Add("standing", standing)
	checks.Add("attempts", "the take's attempt given back; each waits in its old place in line")
	if why == "" {
		checks.Add("note", "none sent; note= tells the next taker why")
	}
	st := &answer.Status{Did: "queue release  " + strings.Join(shorts, ", "), Where: w, Changed: strings.Join(lines, " · "), Checked: checks,
		NoUndo: "a released item is taken again with queue op=take, by whoever takes first"}
	next := []answer.Call{answer.C("queue", "take", "queue", first.q.Name, "request_id", "<new>"), answer.C("queue", "list", "mine", "true")}
	return finish(tx, answer.Answer{Status: st, Next: next}), nil
}

// releaseMany is the release call for every item taken, as one call.
func releaseMany(taken []store.QueueItem) answer.Call {
	var ids []string
	for _, it := range taken {
		ids = append(ids, ID(it.ID))
	}
	return answer.C("queue", "release", "items", "["+strings.Join(ids, ", ")+"]")
}
