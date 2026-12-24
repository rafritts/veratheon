package workspace

import (
	"context"
	"fmt"

	"github.com/rafritts/veratheon/internal/mcp/answer"
	"github.com/rafritts/veratheon/internal/obs"
)

func runOp(ctx context.Context, req Request, op Op, tx *Tx, explain func(error) error) (a answer.Answer) {
	var err error
	func() {
		defer func() {
			if p := recover(); p != nil {
				err = obs.E(obs.Internal, "op panicked", fmt.Errorf("%v", p))
			}
		}()
		a, err = op.Run(ctx, tx)
	}()
	if explain != nil {
		err = explain(err)
	}
	if err == nil {
		return a
	}
	return failure(ctx, req, err)
}
