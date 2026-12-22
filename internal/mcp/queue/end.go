package queue

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/grants"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/roster"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// A taker that emptied a queue could not tell a feeder still working from
// one that had finished: it waited minutes over repeated takes, or opened
// an issue about a stalled feeder. queue op=end is the feeder saying so.
// It is a statement about the queue, not a lock: adding stays open to
// every adder, and the next item added or passed in takes it back.

var endOp = verb.Op{
	Name:          "end",
	NotForSupport: true,
	Summary:       "Say that is all you have to add for now: a take that finds the queue empty then answers at once, naming you, instead of waiting. Not a lock: the next item added or passed in takes it back. Needs to be able to add to the queue.",
	Args: []verb.Arg{
		{Name: "queue", Type: verb.String, Required: true, Summary: "The queue's name.", Example: "research"},
		{Name: "withdraw", Type: verb.Boolean, Summary: "true takes it back: more is coming, so takes wait for work again."},
	},
	Mutates: true,
	Example: []string{"queue", "research"},
	Build: func(args verb.Args) (verb.Work, error) {
		name, err := queueArg(args)
		if err != nil {
			return verb.Work{}, err
		}
		withdraw, err := args.Bool("withdraw")
		if err != nil {
			return verb.Work{}, err
		}
		return verb.Work{Target: store.FolderQueue + name + "/", Run: func(ctx context.Context, tx *workspace.Tx) (answer.Answer, error) {
			a, err := End(ctx, tx, name, withdraw)
			return touched(a, err, Touched{Queue: name})
		}}, nil
	},
}

// End says, as the caller, that is all for now on a queue, or with
// withdraw takes that back. Only a bot that may add says it.
func End(ctx context.Context, tx *workspace.Tx, name string, withdraw bool) (answer.Answer, error) {
	s, ref, err := open(ctx, tx, name, grants.Read)
	if err != nil || ref != nil {
		return answer.Answer{Refusal: ref}, err
	}
	may, ref, err := s.mayAdd(ctx, "")
	if err != nil || ref != nil {
		if ref != nil {
			ref.Why = strings.Replace(ref.Why, nothingAdded, "Only a bot that may add says that is all; nothing was changed.", 1)
		}
		return answer.Answer{Refusal: ref}, err
	}
	q := s.q
	read := answer.C("queue", "read", "queue", q.Name)
	if withdraw == q.EndedAt.IsZero() {
		tx.Unchanged()
		body := fmt.Sprintf("Nobody has said that is all for now on queue %s; nothing was changed, and nothing was written.", q.Name)
		if !withdraw {
			body = fmt.Sprintf("%s already said that is all for now on queue %s %s; nothing was changed, and nothing was written.", s.endedBy(), q.Name, answer.Ago(tx.Now, q.EndedAt))
		}
		return answer.Answer{Body: body, Next: []answer.Call{read}}, nil
	}
	before, said := settings(q), s.endedBy()+" "+answer.Ago(tx.Now, q.EndedAt)
	if withdraw {
		q.EndedAt, q.EndedBy = time.Time{}, ""
	} else {
		q.EndedAt, q.EndedBy = tx.Now, tx.Caller.ID
	}
	if err := store.SaveQueue(ctx, tx.Conn, q); err != nil {
		return answer.Answer{}, err
	}
	if err := record(ctx, tx, store.StructQueue, q.Folder(), before, settings(q)); err != nil {
		return answer.Answer{}, err
	}
	c, err := countsOf(ctx, tx, q.Name)
	if err != nil {
		return answer.Answer{}, err
	}
	w, err := s.where(ctx)
	if err != nil {
		return answer.Answer{}, err
	}
	var checks answer.Checks
	checks.Add("may add", may)
	st := &answer.Status{Did: "queue end  " + q.Name, Where: w, Checked: checks}
	undo := answer.C("queue", "end", "queue", q.Name, "withdraw", "true")
	if withdraw {
		st.Did += "  (withdrawn)"
		st.Changed = fmt.Sprintf("that is all for now, said by %s, taken back: a take that finds %s empty waits for work again", said, q.Name)
		undo = answer.C("queue", "end", "queue", q.Name)
	} else {
		st.Changed = fmt.Sprintf("that is all for now: a take that finds %s empty answers at once, naming you · the next item added or passed in takes it back · %s, %d taken",
			q.Name, waitingCount(c), c.Taken)
	}
	st.Undo = &undo
	return finish(tx, answer.Answer{Status: st, Next: []answer.Call{read}}), nil
}

// endedBy is who said that is all for now on the session's queue: you or
// @name.
func (s *session) endedBy() string { return saidBy(s.tx, s.people, s.q.EndedBy) }

// saidBy names a principal as you or @name.
func saidBy(tx *workspace.Tx, people *roster.People, id string) string {
	who := people.Who(tx, id)
	if who != "you" {
		who = "@" + who
	}
	return who
}

// takeBack takes back a standing "that is all for now" on a queue an item
// has just come into: more work came. It reads the queue afresh, as an add
// of many items reaches it once per item.
func takeBack(ctx context.Context, tx *workspace.Tx, name string) error {
	q, err := store.QueueByName(ctx, tx.Conn, name)
	if err != nil || q.EndedAt.IsZero() {
		return err
	}
	before := settings(q)
	q.EndedAt, q.EndedBy = time.Time{}, ""
	if err := store.SaveQueue(ctx, tx.Conn, q); err != nil {
		return err
	}
	return record(ctx, tx, store.StructQueue, q.Folder(), before, settings(q))
}
