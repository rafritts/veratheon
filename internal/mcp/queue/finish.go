package queue

import (
	"context"
	"fmt"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/grants"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/grantcheck"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/roster"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/work"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

var finishOp = verb.Op{
	Name:          "finish",
	NotForSupport: true,
	Summary:       "Finish items you hold with a result, and pass= each on to the next queue in the same call. items=[…] finishes up to 20, all or none unless partial=true. Final: dry_run=true previews it.",
	Args: []verb.Arg{
		{Name: "id", Type: verb.String, Summary: "The item: 482 or i482.", Example: "482"},
		{Name: "result", Type: verb.String, Summary: "What was done or found, at most 8 KB; the next bot and the human read it.", Example: "Qualified: budget confirmed, notes at #sales/leads/1103"},
		{Name: "pass", Type: verb.String, Summary: `The next queue: its name (the new item carries this payload), {"queue":…, "payload":…, "title":…, "key":…}, or a list of these to fan out. It sends the item on, or back, to any queue you can add to (read on it).`},
		{Name: "payload", Type: verb.String, Summary: "With pass=, the payload of the item passed on, instead of this item's."},
		{Name: "items", Type: verb.List, Summary: `Several: [{"id":482, "result":…, "pass":…, "payload":…}], up to 20. result=, pass= and payload= beside it are every item's unless the item says its own; "pass":null passes that one nowhere.`},
		{Name: "partial", Type: verb.Boolean, Summary: "With items=, finish the ones that can be and list the rest, instead of finishing none."},
		{Name: "declare", Type: verb.String, Summary: "Break a Rule on a pass's queue on purpose, saying why; recorded for the librarian."},
		inQueueArg,
	},
	Mutates: true,
	Example: []string{"id", "482", "result", "Qualified: budget confirmed", "pass", "writing"},
	Build: func(args verb.Args) (verb.Work, error) {
		list, err := readFinishing(args)
		if err != nil {
			return verb.Work{}, err
		}
		partial, err := args.Bool("partial")
		if err != nil {
			return verb.Work{}, err
		}
		declare, err := args.String("declare")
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
			if ref, err := checkInQueue(ctx, tx, in, ids, "finish"); err != nil || ref != nil {
				return answer.Answer{Refusal: ref}, err
			}
			return Finish(ctx, tx, list, partial, strings.TrimSpace(declare))
		}}, nil
	},
}

// finished is what finishing one item did.
type finished struct {
	it       store.QueueItem
	was      string
	standing string
	passed   []passedTo
	repeat   bool // already finished by the caller: nothing changed
	finding  string
}

type passedTo struct {
	queue string
	id    int64
	dup   *store.QueueItem
	rules string
	may   string // what let the caller add there
	back  bool   // to the queue the item came from
}

// Finish finishes items as the caller, all or none unless partial. A
// finish that only repeats earlier finishes changes nothing and uploads
// nothing.
func Finish(ctx context.Context, tx *workspace.Tx, list []finishing, partial bool, declare string) (answer.Answer, error) {
	people, err := roster.Load(ctx, tx)
	if err != nil {
		return answer.Answer{}, err
	}
	f := &finisher{tx: tx, people: people, gate: grantcheck.NewGate(tx), sessions: map[string]*session{}, declare: declare}
	var done []finished
	var refused []string
	for k, one := range list {
		if _, err := tx.Conn.ExecContext(ctx, `SAVEPOINT item`); err != nil {
			return answer.Answer{}, obs.E(obs.Internal, "begin item savepoint", err)
		}
		r, ans, err := f.one(ctx, one)
		if err != nil {
			return answer.Answer{}, err
		}
		if ans != nil {
			if !partial {
				if len(list) > 1 {
					ans.Refusal.Why = fmt.Sprintf("%s: %s Nothing was finished: send partial=true to finish the rest.", Short(one.id), strings.TrimSuffix(ans.Refusal.Why, " Nothing was changed."))
				}
				return *ans, nil
			}
			refused = append(refused, fmt.Sprintf("item %d (%s): %s", k+1, Short(one.id), ans.Refusal.Why))
			if _, err := tx.Conn.ExecContext(ctx, `ROLLBACK TO item`); err != nil {
				return answer.Answer{}, obs.E(obs.Internal, "roll back item", err)
			}
		} else {
			done = append(done, r)
		}
		if _, err := tx.Conn.ExecContext(ctx, `RELEASE item`); err != nil {
			return answer.Answer{}, obs.E(obs.Internal, "release item savepoint", err)
		}
	}
	repeats := 0
	for _, d := range done {
		if d.repeat {
			repeats++
		}
	}
	if repeats == len(done) && len(refused) == 0 {
		tx.Unchanged()
		d := done[0]
		body := fmt.Sprintf("%s was already finished by you %s; nothing was changed, and nothing was written.", Short(d.it.ID), answer.Ago(tx.Now, d.it.FinishedAt))
		if len(done) > 1 {
			body = fmt.Sprintf("All %d items were already finished by you; nothing was changed, and nothing was written.", len(done))
		}
		return answer.Answer{Body: body, Next: []answer.Call{answer.C("queue", "take", "queue", d.it.Queue, "request_id", "<new>")}}, nil
	}
	if repeats == len(done) {
		fix := answer.C("queue", "list", "mine", "true")
		return answer.Answer{Body: "not finished:\n  " + strings.Join(refused, "\n  "),
			Refusal: &answer.Refusal{Code: obs.Conflict, Why: "None of these items could be finished. Nothing was changed.", Fix: &fix}}, nil
	}
	return f.receipt(ctx, done, refused)
}

// journeyResultRunes is how much of a result its finished event keeps.
const journeyResultRunes = 500

// passedOn says whether any pass of the finish made an item. A pass to a
// key the next queue already holds made none.
func (f finished) passedOn() bool {
	for _, p := range f.passed {
		if p.id != 0 && p.dup == nil {
			return true
		}
	}
	return false
}

// finisher carries what a finish call reuses across its items.
type finisher struct {
	tx       *workspace.Tx
	people   *roster.People
	gate     *grantcheck.Gate
	sessions map[string]*session
	declare  string
}

// session opens a queue once per call at level.
func (f *finisher) session(ctx context.Context, name string, level grants.Level) (*session, *answer.Refusal, error) {
	key := name + "/" + level.String()
	if s, ok := f.sessions[key]; ok {
		return s, nil, nil
	}
	s, ref, err := open(ctx, f.tx, name, level)
	if err != nil || ref != nil {
		return nil, ref, err
	}
	f.sessions[key] = s
	return s, nil, nil
}

// one finishes one item and makes its passes. A refusal comes back as an
// answer, with nothing of this item written.
func (f *finisher) one(ctx context.Context, in finishing) (finished, *answer.Answer, error) {
	tx := f.tx
	refuse := func(r *answer.Refusal) (finished, *answer.Answer, error) {
		return finished{}, &answer.Answer{Refusal: r}, nil
	}
	it, err := store.QueueItemByID(ctx, tx.Conn, in.id)
	if obs.CodeOf(err) == obs.NotFound {
		r, err := missingItem(ctx, tx, in.id)
		if err != nil {
			return finished{}, nil, err
		}
		return refuse(r)
	}
	if err != nil {
		return finished{}, nil, err
	}
	s, ref, err := f.session(ctx, it.Queue, grants.Write)
	if err == nil && ref != nil {
		ref, err = rowIDMixup(ctx, tx, it, ref)
	}
	if err != nil {
		return finished{}, nil, err
	} else if ref != nil {
		return refuse(ref)
	}
	if err := settleItem(ctx, tx, s.q, &it); err != nil {
		return finished{}, nil, err
	}
	if it.State == work.Done && it.FinishedBy == tx.Caller.ID {
		return finished{it: it, repeat: true}, nil, nil
	}
	if it.State == work.Done || it.State == work.Dropped {
		fix := answer.C("queue", "read", "id", ID(it.ID))
		return refuse(&answer.Refusal{Code: obs.Conflict, Fix: &fix,
			Why: fmt.Sprintf("%s was already %s by %s %s. Nothing was changed.", Short(it.ID), it.State, f.people.Who(tx, it.FinishedBy), answer.Ago(tx.Now, it.FinishedAt))})
	}
	standing, ref, err := s.mayAct(ctx, it, "finish")
	if err != nil {
		return finished{}, nil, err
	} else if ref != nil {
		return refuse(ref)
	}
	out := finished{was: it.State, standing: standing}
	parent := it
	for _, p := range in.passes {
		t, ref, err := f.session(ctx, p.queue, grants.Read)
		if err != nil {
			return finished{}, nil, err
		} else if ref != nil {
			if ref.Code != obs.NotFound {
				ref.Why = fmt.Sprintf("Passing %s on to queue %s needs %s, and no Grant gives you that. Nothing was finished: %s is still yours.", Short(it.ID), p.queue, queueGrant(grants.Read, p.queue), Short(it.ID))
			}
			return refuse(ref)
		}
		back := ""
		if from, err := f.parentQueue(ctx, it); err != nil {
			return finished{}, nil, err
		} else if from == p.queue {
			back = Short(it.ID)
		}
		may, ref, err := t.mayAdd(ctx, back)
		if err != nil {
			return finished{}, nil, err
		} else if ref != nil {
			ref.Why = strings.Replace(ref.Why, "Nothing was added.", fmt.Sprintf("Nothing was finished: %s is still yours.", Short(it.ID)), 1)
			return refuse(ref)
		}
		item := p.item
		if !p.own {
			item.Payload = it.Payload
		}
		if item.Title == "" {
			item.Title = it.Title
		}
		got, err := put(ctx, tx, f.gate, t.q, item, &parent, f.declare, "finish")
		if err != nil {
			return finished{}, nil, err
		}
		if got.check.stops() {
			again := answer.C("queue", "finish", "id", ID(it.ID), "result", answer.Clip(in.result, 60), "pass", p.queue)
			ans, err := got.check.refusal(f.people, p.queue, "finished", again)
			if err != nil {
				return finished{}, nil, err
			}
			ans.Refusal.Why = fmt.Sprintf("Passing %s on would break a Rule on queue %s. Nothing was finished: %s is still yours.", Short(it.ID), p.queue, Short(it.ID))
			return finished{}, &ans, nil
		}
		out.passed = append(out.passed, passedTo{queue: t.q.Name, id: got.id, dup: got.dup, rules: got.check.rulesFinding(tx.DryRun), may: may, back: back != ""})
	}
	text, err := readResult(ctx, tx, f.gate, it.ID, in.result)
	if err != nil {
		return finished{}, nil, err
	}
	out.finding = text
	it.State, it.Result, it.FinishedBy, it.FinishedAt, it.ChangedAt, it.Reason = work.Done, in.result, tx.Caller.ID, tx.Now, tx.Now, ""
	if err := store.SaveQueueItem(ctx, tx.Conn, it); err != nil {
		return finished{}, nil, err
	}
	// The finished event keeps the start of the result, so the journey a
	// later item shows says what each step concluded.
	ev := store.QueueEvent{ItemID: it.ID, JourneyID: it.JourneyID, Queue: it.Queue, At: tx.Now, Principal: tx.Caller.ID,
		Event: store.ItemFinished, Note: answer.Clip(in.result, journeyResultRunes), Attempt: it.Attempts, Why: tx.Why, RequestID: tx.RequestID}
	if err := store.AddQueueEvent(ctx, tx.Conn, ev); err != nil {
		return finished{}, nil, err
	}
	for _, p := range out.passed {
		if p.id == 0 {
			continue
		}
		ev.Event, ev.ToItem, ev.Note = store.ItemPassed, p.id, p.queue
		if err := store.AddQueueEvent(ctx, tx.Conn, ev); err != nil {
			return finished{}, nil, err
		}
	}
	// The flow to "" counts the finishes that ended the line here; a pass
	// that made an item is counted on its own edge, queue to queue.
	if !out.passedOn() {
		if err := store.AddFlow(ctx, tx.Conn, tx.Now, store.FlowFromQueue, it.Queue, "", 1); err != nil {
			return finished{}, nil, err
		}
	}
	out.it = it
	return out, nil, nil
}

// parentQueue is the queue the item's parent was in, "" for an item added
// directly. Passing an item back there returns work, which the adders Rule
// does not stop.
func (f *finisher) parentQueue(ctx context.Context, it store.QueueItem) (string, error) {
	if it.ParentID == 0 {
		return "", nil
	}
	p, err := store.QueueItemByID(ctx, f.tx.Conn, it.ParentID)
	if obs.CodeOf(err) == obs.NotFound {
		return "", nil
	}
	return p.Queue, err
}
