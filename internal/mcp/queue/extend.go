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

var extendOp = verb.Op{
	Name:          "extend",
	NotForSupport: true,
	Summary:       "Keep items you hold for another lease from now, and leave a progress note the next bot sees if you do not finish.",
	Args: []verb.Arg{
		{Name: "id", Type: verb.String, Summary: "The item: 482 or i482.", Example: "482"},
		{Name: "items", Type: verb.List, Summary: "Several items you hold, up to 20: [482, 483]."},
		{Name: "note", Type: verb.String, Summary: "Where you are, at most 2000 bytes: what is done, where your notes are.", Example: "fetched 3 of 5 pages, see #home/atlas/scratch-1107"},
		{Name: "lease", Type: verb.String, Summary: "How long from now, such as 45m; default the queue's lease, which is also the most you may ask for unless the queue sets lease_max."},
		inQueueArg,
	},
	Mutates: true,
	Example: []string{"id", "482", "note", "fetched 3 of 5 pages"},
	Build: func(args verb.Args) (verb.Work, error) {
		ids, err := idsArg(args)
		if err != nil {
			return verb.Work{}, err
		}
		s, err := args.String("note")
		if err != nil {
			return verb.Work{}, err
		}
		progress, err := text("note", strings.TrimSpace(s), limits.ItemNoteBytes, false)
		if err != nil {
			return verb.Work{}, err
		}
		lease, err := leaseArg(args, "lease")
		if err != nil {
			return verb.Work{}, err
		}
		in, err := inQueue(args)
		if err != nil {
			return verb.Work{}, err
		}
		return verb.Work{Target: "queues/", Run: func(ctx context.Context, tx *workspace.Tx) (answer.Answer, error) {
			if ref, err := checkInQueue(ctx, tx, in, ids, "extend"); err != nil || ref != nil {
				return answer.Answer{Refusal: ref}, err
			}
			return Extend(ctx, tx, ids, progress, lease)
		}}, nil
	},
}

// idsArg reads id= or items=[…].
func idsArg(args verb.Args) ([]int64, error) {
	list, err := args.List("items")
	if err != nil {
		return nil, err
	}
	if len(list) == 0 {
		id, err := idArg(args)
		if err != nil {
			return nil, err
		}
		return []int64{id}, nil
	}
	if args.Has("id") || len(list) > limits.ItemsPerFinish {
		return nil, obs.Ef(obs.BadRequest, nil, "argument items takes up to %d items, instead of id", limits.ItemsPerFinish)
	}
	var out []int64
	for _, v := range list {
		id, err := idOf(v)
		if err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, nil
}

// Extend renews the caller's leases from now. On an item whose lease
// lapsed and nobody took since, it takes the lease up again without
// counting another attempt. All or none.
func Extend(ctx context.Context, tx *workspace.Tx, ids []int64, progress string, lease time.Duration) (answer.Answer, error) {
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
		st, ref, err := s.mayAct(ctx, it, "extend")
		if err != nil || ref != nil {
			return answer.Answer{Refusal: ref}, err
		}
		if !work.Open(it.State) || it.State == work.Stuck && it.TakenBy != tx.Caller.ID {
			fix := answer.C("queue", "read", "id", ID(it.ID))
			return answer.Answer{Refusal: &answer.Refusal{Code: obs.Conflict, Fix: &fix,
				Why: fmt.Sprintf("%s is %s, so there is no lease to extend. Nothing was changed.", Short(it.ID), it.State)}}, nil
		}
		if r := overCap(s.q, lease, "extend", answer.C("queue", "extend", "id", ID(it.ID), "lease", spanArg(s.q.LeaseCap()))); r != nil {
			return answer.Answer{Refusal: r}, nil
		}
		d := lease
		if d == 0 {
			d = s.q.Lease()
		}
		was := it.State
		it.State, it.LeaseUntil, it.ChangedAt = work.Taken, tx.Now.Add(d), tx.Now
		if it.TakenBy == "" {
			it.TakenBy, it.TakenAt = tx.Caller.ID, tx.Now
		}
		if was == work.Stuck {
			it.FinishedAt, it.Reason = time.Time{}, ""
		}
		if progress != "" {
			it.Progress, it.ProgressAt = progress, tx.Now
		}
		if err := store.SaveQueueItem(ctx, tx.Conn, it); err != nil {
			return answer.Answer{}, err
		}
		if err := store.AddQueueEvent(ctx, tx.Conn, store.QueueEvent{ItemID: it.ID, JourneyID: it.JourneyID, Queue: it.Queue, At: tx.Now,
			Principal: tx.Caller.ID, Event: store.ItemExtended, Note: progress, Attempt: it.Attempts, Why: tx.Why, RequestID: tx.RequestID}); err != nil {
			return answer.Answer{}, err
		}
		l := fmt.Sprintf("%s yours until %s", Short(it.ID), leaseEnd(tx.Now, it.LeaseUntil))
		if was != work.Taken {
			l += " (its lease had lapsed; taken up again, no attempt counted)"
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
	checks.Add("lease", leaseCheck(first.q, lease)+", from now")
	if progress != "" {
		checks.Add("progress note", "kept; the next bot to take it sees it")
	} else {
		checks.Add("progress note", "none sent; note= tells the next bot where you got to")
	}
	others, err := othersHeld(ctx, tx, ids)
	if err != nil {
		return answer.Answer{}, err
	}
	next := []answer.Call{answer.C("queue", "finish", "id", ID(ids[0]), "result", "…")}
	if len(others) > 0 {
		var ls, all []string
		for _, id := range ids {
			all = append(all, ID(id))
		}
		for _, it := range others {
			ls = append(ls, Short(it.ID)+" until "+leaseEnd(tx.Now, it.LeaseUntil))
			all = append(all, ID(it.ID))
		}
		checks.Add("still on their old lease", strings.Join(ls, ", ")+"; items=[…] extends several in one call")
		next = append([]answer.Call{answer.C("queue", "extend", "items", "["+strings.Join(all, ", ")+"]", "note", "…")}, next...)
	}
	st := &answer.Status{Did: "queue extend  " + strings.Join(shorts, ", "), Where: w, Changed: strings.Join(lines, " · "), Checked: checks,
		NoUndo: "a lease is not shortened; finish or fail the item when you are done"}
	return finish(tx, answer.Answer{Status: st, Next: next}), nil
}

// othersHeld is the items the caller holds under a live lease that this
// extend left alone: an extend renews only what it names, and a bot that
// extended one id took the others to be renewed with it.
func othersHeld(ctx context.Context, tx *workspace.Tx, ids []int64) ([]store.QueueItem, error) {
	held, err := store.HeldQueueItems(ctx, tx.Conn, tx.Caller.ID)
	if err != nil {
		return nil, err
	}
	named := map[int64]bool{}
	for _, id := range ids {
		named[id] = true
	}
	var out []store.QueueItem
	for _, it := range held {
		if !named[it.ID] && it.LeaseUntil.After(tx.Now) {
			out = append(out, it)
		}
	}
	return out, nil
}
