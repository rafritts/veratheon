package server

import (
	"context"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/comment"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// offerDone adds comment op=done to the next: line of an accepted change
// whose why names an open thread ("c41: fixed the figure"): the light link
// from a change to the comment that asked for it.
func offerDone(run func(context.Context, *workspace.Tx) (answer.Answer, error), why string) func(context.Context, *workspace.Tx) (answer.Answer, error) {
	return func(ctx context.Context, tx *workspace.Tx) (answer.Answer, error) {
		a, err := run(ctx, tx)
		if err != nil || a.Refused() || a.Status == nil {
			return a, err
		}
		done, err := comment.DoneFor(ctx, tx, why)
		if err != nil {
			return answer.Answer{}, err
		}
		if done != nil {
			a.Next = comment.WithDone(a.Next, *done)
		}
		return a, nil
	}
}
