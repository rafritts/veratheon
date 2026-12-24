package enter

import (
	"context"

	"github.com/rafritts/veratheon/internal/mcp/answer"
	"github.com/rafritts/veratheon/internal/mcp/verb"
	"github.com/rafritts/veratheon/internal/workspace"
)

func (e *enter) briefingOp() verb.Op {
	return verb.Op{
		Name:    "briefing",
		Summary: "Workspace standing, open comments/issues/queues, Conventions, areas, and verb reference.",
		Build: func(verb.Args) (verb.Work, error) {
			return verb.Work{WhileDeleting: true, Run: func(ctx context.Context, tx *workspace.Tx) (answer.Answer, error) {
				body, next, err := e.briefing(ctx, tx.Conn, tx.Caller, tx.Now)
				if err != nil {
					return answer.Answer{}, err
				}
				tx.BeginSession()
				return answer.Answer{Body: body, Next: next}, nil
			}}, nil
		},
	}
}
