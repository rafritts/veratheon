package queue

import (
	"context"
	"fmt"
	"strings"

	"github.com/rafritts/veratheon/internal/limits"
	"github.com/rafritts/veratheon/internal/mcp/answer"
	"github.com/rafritts/veratheon/internal/mcp/locate"
	"github.com/rafritts/veratheon/internal/mcp/verb"
	"github.com/rafritts/veratheon/internal/obs"
	"github.com/rafritts/veratheon/internal/store"
	"github.com/rafritts/veratheon/internal/workspace"
)

var createOp = verb.Op{
	Name:    "create",
	Summary: "Make a queue.",
	Args: []verb.Arg{
		{Name: "name", Type: verb.String, Required: true, Summary: "Lower case letters, digits and -, at most 40 bytes.", Example: "research", Mend: verb.MendName('-', limits.QueueNameBytes)},
		{Name: "description", Type: verb.String, Summary: "What an item is, where items come from and what is left out, and what done means; every taker is shown it. At most 2000 bytes.", Example: "One lead from general_leads with 5+ staff (smaller ones are left out). Done means a verdict in the result."},
		{Name: "lease", Type: verb.String, Summary: "How long a take or extend holds an item when it asks for nothing else, such as 45m; default 30m. Also the most one may ask for, unless lease_max is set."},
		{Name: "lease_max", Type: verb.String, Summary: "The most one take or extend may ask for, such as 4h; at least the lease, at most 24h."},
		{Name: "attempts", Type: verb.Integer, Summary: "Tries before an item goes on the stuck pile; default 3, at most 20."},
	},
	Mutates: true,
	Build: func(args verb.Args) (verb.Work, error) {
		c, err := readCreate(args)
		if err != nil {
			return verb.Work{}, err
		}
		return verb.Work{Target: "queues/", Run: func(ctx context.Context, tx *workspace.Tx) (answer.Answer, error) {
			a, err := Create(ctx, tx, c)
			return touched(a, err, Touched{Queue: c.Name})
		}}, nil
	},
}

// Creating is what a new queue is made with.
type Creating struct {
	Name, Description string
	LeaseMinutes      int
	LeaseMaxMinutes   int // 0: none set
	Attempts          int
}

func readCreate(args verb.Args) (Creating, error) {
	s, err := args.Need("name")
	if err != nil {
		return Creating{}, err
	}
	c := Creating{LeaseMinutes: limits.LeaseMinutesDefault, Attempts: limits.AttemptsDefault}
	if c.Name, err = CheckName("name", s); err != nil {
		return Creating{}, err
	}
	d, err := args.String("description")
	if err != nil {
		return Creating{}, err
	}
	if c.Description, err = text("description", strings.TrimSpace(d), limits.QueueDescBytes, false); err != nil {
		return Creating{}, err
	}
	if lease, err := leaseArg(args, "lease"); err != nil {
		return Creating{}, err
	} else if lease > 0 {
		c.LeaseMinutes = int(lease.Minutes())
	}
	if max, err := leaseArg(args, "lease_max"); err != nil {
		return Creating{}, err
	} else if max > 0 {
		c.LeaseMaxMinutes = int(max.Minutes())
	}
	if err := leaseWithinMax(c.LeaseMinutes, c.LeaseMaxMinutes); err != nil {
		return Creating{}, err
	}
	if args.Has("attempts") {
		if c.Attempts, err = attemptsArg(args); err != nil {
			return Creating{}, err
		}
	}
	return c, nil
}

func attemptsArg(args verb.Args) (int, error) {
	n, err := args.Int("attempts", 0)
	if err != nil {
		return 0, err
	}
	if n < 1 || n > limits.AttemptsMax {
		return 0, obs.Ef(obs.BadRequest, nil, "argument attempts must be 1 to %d", limits.AttemptsMax)
	}
	return n, nil
}

// Create makes a queue.
func Create(ctx context.Context, tx *workspace.Tx, c Creating) (answer.Answer, error) {
	old, err := store.QueueByName(ctx, tx.Conn, c.Name)
	switch {
	case err == nil:
		fix := answer.C("queue", "read", "queue", c.Name)
		why := fmt.Sprintf("There is already a queue %s. Nothing was changed.", c.Name)
		if !old.RemovedAt.IsZero() {
			why = fmt.Sprintf("Queue %s was removed %s, and a removed queue's name is not used again, so its old items keep one meaning. Nothing was changed.", c.Name, clockOn(tx.Now, old.RemovedAt))
			fix = answer.C("queue", "create", "name", c.Name+"-2")
		}
		return answer.Answer{Refusal: &answer.Refusal{Code: obs.Conflict, Why: why, Fix: &fix}}, nil
	case obs.CodeOf(err) != obs.NotFound:
		return answer.Answer{}, err
	}
	n, err := store.QueueCount(ctx, tx.Conn)
	if err != nil {
		return answer.Answer{}, err
	}
	if n >= limits.QueuesPerWorkspace {
		return answer.Answer{}, obs.Ef(obs.TooLarge, nil, "a workspace holds at most %d queues", limits.QueuesPerWorkspace)
	}
	q := store.Queue{Name: c.Name, Description: c.Description, LeaseMinutes: c.LeaseMinutes, LeaseMaxMinutes: c.LeaseMaxMinutes, Attempts: c.Attempts, CreatedBy: tx.Caller.ID, CreatedAt: tx.Now}
	if q.Description != "" {
		q.DescribedAt = tx.Now
	}
	if err := store.InsertQueue(ctx, tx.Conn, q); err != nil {
		return answer.Answer{}, err
	}
	on := q.Folder()
	if err := record(ctx, tx, store.StructQueue, on, "", settings(q)); err != nil {
		return answer.Answer{}, err
	}
	pl, err := locate.Path(ctx, tx, on)
	if err != nil {
		return answer.Answer{}, err
	}
	var checks answer.Checks
	checks.Add("lease", leaseCheck(q, 0))
	checks.Add("attempts", fmt.Sprintf("%d before the stuck pile", q.Attempts))
	checks.Add("Rules", "a Rule on "+on+" or area queues applies to every item added")
	var body string
	if q.Description == "" {
		body = "No description: say in one what an item is, where items come from and what is left out, and what done means (queue op=change description=…); every taker is shown it."
	}
	st := &answer.Status{Did: "queue create  " + q.Name, Where: "queue " + q.Name + " · " + pl.String(),
		Changed: fmt.Sprintf("queue %s made", q.Name), Checked: checks,
		NoUndo: fmt.Sprintf("a queue is removed with queue op=change queue=%s remove=true while nothing in it is open", q.Name)}
	next := []answer.Call{
		answer.C("queue", "add", "queue", q.Name, "payload", "…", "key", "…"),
		answer.C("queue", "take", "queue", q.Name, "request_id", "<new>"),
		answer.C("library", "rule", "action", "add", "on", on, "kind", "…"),
	}
	return finish(tx, answer.Answer{Body: body, Status: st, Next: next}), nil
}

func record(ctx context.Context, tx *workspace.Tx, kind, target, before, after string) error {
	return store.RecordStructureChange(ctx, tx.Conn, store.StructureChange{At: tx.Now, PrincipalID: tx.Caller.ID,
		Kind: kind, Target: target, Before: before, After: after, RequestID: tx.RequestID, Why: tx.Why})
}

// settings is a queue's settings as a structure change keeps them.
func settings(q store.Queue) string {
	s := fmt.Sprintf("lease %dm · attempts %d", q.LeaseMinutes, q.Attempts)
	if q.LeaseMaxMinutes > 0 {
		s = fmt.Sprintf("lease %dm · lease_max %dm · attempts %d", q.LeaseMinutes, q.LeaseMaxMinutes, q.Attempts)
	}
	if !q.PausedAt.IsZero() {
		s += " · paused"
	}
	if !q.EndedAt.IsZero() {
		s += " · that is all for now"
	}
	return s
}
