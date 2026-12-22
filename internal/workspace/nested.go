package workspace

import (
	"context"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

// RunNested runs one step of a larger change (a batch) inside tx, in its
// own savepoint. The step is answered exactly as it would be on its own: an
// error, a panic included, becomes the same refusal, with the missing Grant
// and the call that asks for it. A refused step leaves none of its changes
// behind; the steps before it keep theirs. A non-nil error means the
// savepoint itself failed and the whole change must fail.
func (tx *Tx) RunNested(ctx context.Context, verbName, opName string, run func(context.Context, *Tx) (answer.Answer, error)) (answer.Answer, error) {
	if _, err := tx.Conn.ExecContext(ctx, `SAVEPOINT step`); err != nil {
		return answer.Answer{}, obs.E(obs.Internal, "begin step savepoint", err)
	}
	step := *tx
	step.counts = obs.Counts{}
	step.override = false
	step.ranked = nil
	step.rankedOp = false
	step.sources = nil
	step.missing = ""
	step.became = ""
	step.unchanged = false
	step.quiet = false
	step.marks = seenMarks{}
	a := runOp(ctx, Request{Verb: verbName, Op: opName}, Op{Mutates: true, Run: run}, &step, tx.explain)
	if a.Refused() {
		if _, err := tx.Conn.ExecContext(ctx, `ROLLBACK TO step`); err != nil {
			if a.Code() == obs.Timeout {
				return answer.Answer{}, obs.E(obs.Timeout, "step timed out and SQLite rolled the transaction back", err)
			}
			if a.Code() == obs.SizeCap {
				return answer.Answer{}, obs.E(obs.SizeCap, "step refused at the size cap and SQLite rolled the transaction back", said(a.Refusal.Why))
			}
			return answer.Answer{}, obs.E(obs.Internal, "roll back refused step", err)
		}
	}
	if _, err := tx.Conn.ExecContext(ctx, `RELEASE step`); err != nil {
		return answer.Answer{}, obs.E(obs.Internal, "release step savepoint", err)
	}
	if !a.Refused() {
		tx.counts.RowsReturned += step.counts.RowsReturned
		tx.counts.RowsChanged += step.counts.RowsChanged
		tx.counts.Bytes += step.counts.Bytes
		if step.override {
			tx.override = true
		}
		if step.rankedOp {
			tx.rankedOp = true
		}
		tx.ranked = append(tx.ranked, step.ranked...)
		for src := range step.sources {
			if tx.sources == nil {
				tx.sources = map[string]bool{}
			}
			tx.sources[src] = true
		}
		tx.addMarks(step.marks)
		if step.became != "" {
			tx.became = step.became
		}
	}
	return a, nil
}
