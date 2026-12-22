package queue

import (
	"context"
	"errors"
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

var failOp = verb.Op{
	Name:          "fail",
	NotForSupport: true,
	Summary:       "Give back items you could not finish, saying why: each waits for another try, or goes on the stuck pile when tries run out or retry=false. Never dropped.",
	Args: []verb.Arg{
		{Name: "id", Type: verb.String, Summary: "The item: 482 or i482.", Example: "482"},
		{Name: "reason", Type: verb.String, Summary: "What went wrong, for the next bot and the human; at most 2000 bytes.", Example: "sales_leads/877 has no email"},
		{Name: "retry", Type: verb.Boolean, Summary: "false sets it aside: the item goes on the stuck pile for a person or a manager. Default true."},
		{Name: "not_before", Type: verb.String, Summary: "Retry no sooner than this time or span (2h, 3d); at most 30 days."},
		{Name: "items", Type: verb.List, Summary: `Several, all or none: [{"id":482, "reason":…, "retry":false}], up to 20.`},
		inQueueArg,
	},
	Mutates: true,
	Example: []string{"id", "482", "reason", "sales_leads/877 has no email"},
	Build: func(args verb.Args) (verb.Work, error) {
		list, err := readFailing(args)
		if err != nil {
			return verb.Work{}, err
		}
		in, err := inQueue(args)
		if err != nil {
			return verb.Work{}, err
		}
		var ids []int64
		for _, f := range list {
			ids = append(ids, f.id)
		}
		return verb.Work{Target: "queues/", Run: func(ctx context.Context, tx *workspace.Tx) (answer.Answer, error) {
			if ref, err := checkInQueue(ctx, tx, in, ids, "fail"); err != nil || ref != nil {
				return answer.Answer{Refusal: ref}, err
			}
			return Fail(ctx, tx, list)
		}}, nil
	},
}

// failing is one item to give back.
type failing struct {
	id     int64
	reason string
	retry  bool
	nb     later
}

func readFailing(args verb.Args) ([]failing, error) {
	list, err := objects(args, "items")
	if err != nil {
		return nil, err
	}
	if len(list) == 0 {
		if !args.Has("id") {
			return nil, obs.E(obs.BadRequest, "argument id is required (or items=[…]): the item you could not finish", nil)
		}
		f, err := readOneFail(args)
		return []failing{f}, err
	}
	for _, n := range []string{"id", "reason", "retry", "not_before"} {
		if args.Has(n) {
			return nil, obs.E(obs.BadRequest, "argument items is sent instead of id, reason, retry and not_before, not with them", nil)
		}
	}
	if len(list) > limits.ItemsPerFinish {
		return nil, obs.Ef(obs.TooLarge, nil, "argument items holds more than %d items", limits.ItemsPerFinish)
	}
	seen := map[int64]bool{}
	var out []failing
	for k, m := range list {
		f, err := readOneFail(verb.Args(m))
		if err != nil {
			var e *obs.Error
			if !errors.As(err, &e) {
				return nil, err
			}
			return nil, obs.Ef(e.Code, e.Cause, "argument items item %d: %s", k+1, strings.TrimPrefix(e.Msg, "argument "))
		}
		if seen[f.id] {
			return nil, obs.Ef(obs.BadRequest, nil, "argument items item %d: the same item twice", k+1)
		}
		seen[f.id] = true
		out = append(out, f)
	}
	return out, nil
}

func readOneFail(args verb.Args) (failing, error) {
	id, err := idArg(args)
	if err != nil {
		return failing{}, err
	}
	s, err := args.Need("reason")
	if err != nil {
		return failing{}, err
	}
	reason, err := text("reason", strings.TrimSpace(s), limits.ItemNoteBytes, false)
	if err != nil {
		return failing{}, err
	}
	f := failing{id: id, reason: reason, retry: true}
	if args.Has("retry") {
		if f.retry, err = args.Bool("retry"); err != nil {
			return failing{}, err
		}
	}
	f.nb, err = laterArg(args, "not_before")
	return f, err
}

// Fail gives items back, all or none: each to waiting at the back of the
// line, or to the stuck pile when the caller gives up or the queue's
// attempts are spent.
func Fail(ctx context.Context, tx *workspace.Tx, list []failing) (answer.Answer, error) {
	var done []failedItem
	for _, f := range list {
		if _, err := tx.Conn.ExecContext(ctx, `SAVEPOINT item`); err != nil {
			return answer.Answer{}, obs.E(obs.Internal, "begin item savepoint", err)
		}
		d, ref, err := failOne(ctx, tx, f)
		if err != nil {
			return answer.Answer{}, err
		}
		if ref != nil {
			if len(list) > 1 {
				ref.Why = fmt.Sprintf("%s: %s Nothing was given back: fail the others without it.", Short(f.id), strings.TrimSuffix(ref.Why, " Nothing was changed."))
			}
			return answer.Answer{Refusal: ref}, nil
		}
		if _, err := tx.Conn.ExecContext(ctx, `RELEASE item`); err != nil {
			return answer.Answer{}, obs.E(obs.Internal, "release item savepoint", err)
		}
		done = append(done, d)
	}
	return failReceipt(ctx, tx, done)
}

// failedItem is what giving one item back did.
type failedItem struct {
	s        *session
	it       store.QueueItem
	changed  string
	then     string // what comes of a stuck item, after the reason
	standing string
	setAside bool // retry=false: stuck by the caller's choice
}

func failOne(ctx context.Context, tx *workspace.Tx, f failing) (failedItem, *answer.Refusal, error) {
	s, it, ref, err := loadItem(ctx, tx, f.id, grants.Write)
	if err != nil || ref != nil {
		return failedItem{}, ref, err
	}
	if err := checkLater("not_before", f.nb, tx.Now); err != nil {
		return failedItem{}, nil, err
	}
	if err := settleItem(ctx, tx, s.q, &it); err != nil {
		return failedItem{}, nil, err
	}
	standing, ref, err := s.mayAct(ctx, it, "fail")
	if err != nil || ref != nil {
		return failedItem{}, ref, err
	}
	if !work.Open(it.State) {
		fix := answer.C("queue", "read", "id", ID(it.ID))
		return failedItem{}, &answer.Refusal{Code: obs.Conflict, Fix: &fix, Why: fmt.Sprintf("%s is already %s. Nothing was changed.", Short(it.ID), it.State)}, nil
	}
	was := it.State
	it.State = work.AfterFail(it.Attempts, s.q.Attempts, !f.retry)
	it.TakenBy, it.LeaseUntil, it.Reason, it.ChangedAt = "", time.Time{}, f.reason, tx.Now
	event := store.ItemFailed
	if !f.retry {
		event = store.ItemGaveUp
	}
	changed, then := fmt.Sprintf("%s %s → ", Short(it.ID), was), ""
	if it.State == work.Stuck {
		it.FinishedAt = tx.Now
		// "You gave up" read as the bot's failure when the
		// workspace's own process said to set such items aside.
		why := "you set it aside: retry=false"
		if f.retry {
			why = fmt.Sprintf("its %d attempts are spent", s.q.Attempts)
		}
		changed += "stuck (" + why + ")"
		then = ": a manager requeues it, drops it, or opens an issue from it"
	} else {
		it.ReadyAt = tx.Now
		if t := f.nb.from(tx.Now); t.After(it.ReadyAt) {
			it.ReadyAt = t
		}
		changed += fmt.Sprintf("waiting at the back of the line for attempt %d of %d", it.Attempts+1, s.q.Attempts)
		if it.ReadyAt.After(tx.Now) {
			changed += ", not before " + clockOn(tx.Now, it.ReadyAt)
		}
	}
	if err := store.SaveQueueItem(ctx, tx.Conn, it); err != nil {
		return failedItem{}, nil, err
	}
	ev := store.QueueEvent{ItemID: it.ID, JourneyID: it.JourneyID, Queue: it.Queue, At: tx.Now, Principal: tx.Caller.ID,
		Event: event, Note: f.reason, Attempt: it.Attempts, Why: tx.Why, RequestID: tx.RequestID}
	if err := store.AddQueueEvent(ctx, tx.Conn, ev); err != nil {
		return failedItem{}, nil, err
	}
	if it.State == work.Stuck && event == store.ItemFailed {
		ev.Event, ev.Note = store.ItemStuck, fmt.Sprintf("attempt %d of %d failed", it.Attempts, s.q.Attempts)
		if err := store.AddQueueEvent(ctx, tx.Conn, ev); err != nil {
			return failedItem{}, nil, err
		}
	}
	return failedItem{s: s, it: it, changed: changed, then: then, standing: standing, setAside: !f.retry}, nil, nil
}
