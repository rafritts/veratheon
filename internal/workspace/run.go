package workspace

import (
	"context"
	"fmt"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

// runOp runs the op and turns whatever it does, a panic included, into an
// answer. A panic is a defect in a verb; it must not take the call's
// transaction, the checkout group or the process with it. explain, when
// not nil, may replace the op's error (the file size cap, Config.Limit).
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
	ref := failure(ctx, req, err).Refusal
	switch ref.Code {
	case obs.NoReadGrant, obs.NoWriteGrant, obs.NoManageGrant:
		if tx.missing != "" {
			ref.Missing = tx.missing
			ref.Fix, ref.Ask = askForGrant(ctx, tx, tx.missing)
		}
	}
	return answer.Answer{Refusal: ref}
}
