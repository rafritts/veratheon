package enter

import (
	"context"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

func (e *enter) briefingOp() verb.Op {
	return verb.Op{
		Name:    "briefing",
		Summary: "Who you are, your home folder, the areas, your Grants, the Conventions, and what to do now.",
		Build: func(verb.Args) (verb.Work, error) {
			// Served while deletion is requested, so a bot learns that first
			// and how the workspace is kept.
			return verb.Work{WhileDeleting: true, Run: func(ctx context.Context, tx *workspace.Tx) (answer.Answer, error) {
				body, next, err := e.briefing(ctx, tx.Conn, tx.Caller, tx.Now)
				if err != nil {
					return answer.Answer{}, err
				}
				// A session starts here: what this caller was shown whole
				// before is shown whole again (workspace/seen.go). The
				// briefing stays a read: this is kept in memory.
				tx.BeginSession()
				return answer.Answer{Body: body, Next: next}, nil
			}}, nil
		},
	}
}
