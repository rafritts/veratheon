package verb

import (
	"context"

	"github.com/rafritts/veratheon/internal/mcp/answer"
	"github.com/rafritts/veratheon/internal/workspace"
)

// WorkspaceOp is the op a door hands workspace.Service for this work: the
// write path when the op or the work mutates, the work's Outside and
// archived and deleting flags, and Run.
func WorkspaceOp(v Verb, op Op, w Work) workspace.Op {
	return workspace.Op{
		Mutates:       op.Mutates || w.Mutates,
		Outside:       w.Outside,
		WhileArchived: w.WhileArchived,
		WhileDeleting: w.WhileDeleting,
		Run:           w.Run,
		After:         w.After,
	}
}

// ReadyOp is the op a door hands workspace.Service for the check between a
// waiting call's runs (Work.Ready). ok is false when the work has no check.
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
	return workspace.Op{WhileArchived: w.WhileArchived, WhileDeleting: w.WhileDeleting, Run: check}, true
}
