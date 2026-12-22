package batch

import (
	"context"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// run is one batch call. It may run more than once on fresh copies of the
// file before one run is uploaded, so each run starts its results over.
type run struct {
	steps   []step
	cont    bool
	results []answer.Answer // the latest run's, one per step; zero for a step not reached
}

func (r *run) do(ctx context.Context, tx *workspace.Tx) (answer.Answer, error) {
	r.results = make([]answer.Answer, len(r.steps))
	why := tx.Why
	defer func() { tx.Why = why }()
	for i, s := range r.steps {
		a := answer.Answer{}
		switch {
		case s.refusal != nil:
			a = *s.refusal
		default:
			tx.Why = why
			if s.Why != "" {
				tx.Why = s.Why
			}
			var err error
			if a, err = tx.RunNested(ctx, s.Verb, s.Op, s.Run); err != nil {
				return answer.Answer{}, err
			}
			if a.Code() == obs.NeedsConfirm {
				// The step's preview was rolled back with it: nothing ran.
				a = answer.Answer{Refusal: &answer.Refusal{Code: obs.NeedsConfirm,
					Why: s.label + " is risky, so it takes two calls of its own, the preview and the confirmation; a batch cannot carry that. Send it on its own."}}
			}
		}
		r.results[i] = a
		if a.Refused() && !r.cont {
			return r.refused(i), nil
		}
	}
	return r.report(tx), nil
}

// after runs what each step that changed something must do outside the
// workspace (a step's own Work.After), in order. It is the batch's own
// After, so it runs only once the whole batch was accepted, not as a dry
// run and not replayed; a step's results are the latest run's.
func (r *run) after(ctx context.Context) {
	for i, s := range r.steps {
		if s.After == nil || i >= len(r.results) || r.results[i].Refused() || r.results[i].Status == nil {
			continue
		}
		s.After(ctx)
	}
}
