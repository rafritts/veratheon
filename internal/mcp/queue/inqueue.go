package queue

import (
	"context"
	"fmt"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/grants"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// inQueueArg is the queue= finish, fail, extend and release take only as
// a check: take, read and add need it, and two of five bots sent it to
// finish too and lost the call. It is listed last with a short summary
// so help does not teach it as needed.
var inQueueArg = verb.Arg{Name: "queue", Type: verb.String, Summary: "Optional check: the items' queue."}

// inQueue reads the optional queue=; "" when not sent.
func inQueue(args verb.Args) (string, error) {
	if !args.Has("queue") {
		return "", nil
	}
	return queueArg(args)
}

// checkInQueue refuses, before anything is written, when an item named is
// in a queue other than name. An item that does not exist, or whose queue
// the caller may not act on, is left to the op's own refusal, so the
// check tells nobody where an item they cannot reach is.
func checkInQueue(ctx context.Context, tx *workspace.Tx, name string, ids []int64, op string) (*answer.Refusal, error) {
	if name == "" {
		return nil, nil
	}
	for _, id := range ids {
		it, err := store.QueueItemByID(ctx, tx.Conn, id)
		if obs.CodeOf(err) == obs.NotFound {
			continue
		}
		if err != nil {
			return nil, err
		}
		if strings.EqualFold(it.Queue, name) {
			continue
		}
		d, err := tx.Decide(grants.Write, folder(it.Queue))
		if err != nil {
			return nil, err
		}
		if !d.Allowed {
			continue
		}
		fix := answer.C("queue", "read", "id", ID(it.ID))
		why := fmt.Sprintf("%s is in queue %s, not %s, so queue op=%s did nothing. Nothing was changed. queue= is only a check: leave it out, or name the queue the items are in.",
			Short(it.ID), it.Queue, name, op)
		return &answer.Refusal{Code: obs.Conflict, Why: why, Fix: &fix}, nil
	}
	return nil, nil
}
