package queue

import (
	"context"
	"fmt"
	"strings"

	"github.com/rafritts/veratheon/internal/mcp/answer"
	"github.com/rafritts/veratheon/internal/mcp/verb"
	"github.com/rafritts/veratheon/internal/obs"
	"github.com/rafritts/veratheon/internal/store"
	"github.com/rafritts/veratheon/internal/work"
	"github.com/rafritts/veratheon/internal/workspace"
)

// inQueueArg is the queue= finish, fail, extend and release take only as
// a check: take, read and add need it, and sending it to finish by habit
// should check rather than fail as unknown. It is listed last with a short
// summary so help does not teach it as needed.
var inQueueArg = verb.Arg{Name: "queue", Type: verb.String, Summary: "Optional check: the items' queue."}

// inQueue reads the optional queue=; "" when not sent.
func inQueue(args verb.Args) (string, error) {
	if !args.Has("queue") {
		return "", nil
	}
	return queueArg(args)
}

// checkInQueue refuses, before anything is written, when an item named is
// in a queue other than name. An item that does not exist is left to the
// op's own refusal.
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
		fix := answer.C("queue", "read", "id", ID(it.ID))
		why := fmt.Sprintf("%s is in queue %s, not %s, so queue op=%s did nothing. Nothing was changed. queue= is only a check: leave it out, or name the queue the items are in.",
			Short(it.ID), it.Queue, name, op)
		ref := &answer.Refusal{Code: obs.Conflict, Why: why, Fix: &fix}
		if !work.Holding(itemOf(it), tx.Caller.ID) {
			ref, err = rowIDMixup(ctx, tx, it, ref)
			if err != nil {
				return nil, err
			}
		}
		return ref, nil
	}
	return nil, nil
}
