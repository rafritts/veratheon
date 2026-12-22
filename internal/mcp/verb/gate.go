package verb

import (
	"context"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// Gated is the work's Run behind the op's rank gate: a caller below
// Op.Rank is refused with obs.RankRequired before Run is reached, and
// veratheon-support is refused an op marked NotForSupport. Every door runs
// ops through it, batch steps included, and so does every harness that
// runs ops the way a door does, so a test of an op meets the same gate a
// bot does.
func Gated(v Verb, op Op, run func(context.Context, *workspace.Tx) (answer.Answer, error)) func(context.Context, *workspace.Tx) (answer.Answer, error) {
	if op.Rank == "" && !op.NotForSupport {
		return run
	}
	return func(ctx context.Context, tx *workspace.Tx) (answer.Answer, error) {
		if op.NotForSupport && tx.Caller.Kind == store.KindSupport {
			return answer.Answer{Refusal: &answer.Refusal{Code: obs.NotForSupport, Missing: "the workspace's owner, for " + v.Name + " op=" + op.Name}}, nil
		}
		if RankOrder(string(tx.Caller.Rank)) < RankOrder(op.Rank) {
			r := &answer.Refusal{Code: obs.RankRequired, Missing: "rank " + op.Rank + " or above, for " + v.Name + " op=" + op.Name}
			return answer.Answer{Refusal: r}, nil
		}
		return run(ctx, tx)
	}
}

// RankOrder places ranks from the bottom; unknown names sit below all.
func RankOrder(r string) int {
	switch r {
	case "none":
		return 1
	case "working":
		return 2
	case "librarian":
		return 3
	case "chief_of_staff":
		return 4
	case "human":
		return 5
	}
	return 0
}

// WorkspaceOp is the op a door hands workspace.Service for this work: the
// write path when the op or the work mutates, the work's Outside and
// archived and deleting flags, and Run behind the rank gate. Every door
// builds its op here, so a flag added to Work reaches every door.
func WorkspaceOp(v Verb, op Op, w Work) workspace.Op {
	return workspace.Op{
		Mutates:       op.Mutates || w.Mutates,
		Outside:       w.Outside,
		WhileArchived: w.WhileArchived,
		WhileDeleting: w.WhileDeleting,
		Run:           Gated(v, op, w.Run),
		After:         w.After,
	}
}

// ReadyOp is the op a door hands workspace.Service for the check between a
// waiting call's runs (Work.Ready), behind the same rank gate as Run: it
// answers Again with the soonest moment while nothing is ready, and
// without Again once something is. ok is false when the work has no check.
func ReadyOp(v Verb, op Op, w Work) (wop workspace.Op, ok bool) {
	if w.Ready == nil {
		return workspace.Op{}, false
	}
	check := func(ctx context.Context, tx *workspace.Tx) (answer.Answer, error) {
		ready, at, err := w.Ready(ctx, tx)
		if err != nil || ready {
			return answer.Answer{}, err
		}
		return answer.Answer{Again: &answer.Again{At: at}}, nil
	}
	return workspace.Op{WhileArchived: w.WhileArchived, WhileDeleting: w.WhileDeleting, Run: Gated(v, op, check)}, true
}
