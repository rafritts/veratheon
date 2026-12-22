// Package batch is the batch verb: several changes sent as one call and
// applied as one change, all or none by default, with one upload and one
// status block. Each step is checked and built by the MCP door exactly as
// it would be on its own (op, arguments, rank) and runs the same Grant and
// Rule checks, inside the batch's transaction. See VERATHEON_APP.md section
// 5, "Working on the whole workspace".
package batch

import (
	"context"

	"github.com/rafritts/veratheon-tyrant/internal/limits"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// MaxSteps is the most steps one batch carries.
const MaxSteps = limits.BatchSteps

// Name is the verb's name; a step may not name it.
const Name = "batch"

// New returns the batch verb over the verbs its steps may name: every
// other verb in the registry.
func New(verbs []verb.Verb) verb.Verb {
	b := &batcher{verbs: verbs}
	return verb.Verb{
		Name:      Name,
		Summary:   "Several changes as one, all or none: steps=[{verb, op, …args}].",
		DefaultOp: "run",
		Ops: []verb.Op{{
			Name:    "run",
			Summary: "Up to 20 changes in order, as one change.",
			Args: []verb.Arg{
				{Name: "steps", Type: verb.List, Required: true, Summary: `Calls: {"verb":"note","op":"write",…}; at most 20.`, Example: `[{"verb": "note", "op": "write", "path": "general/a", "body": "A"}, {"verb": "note", "op": "write", "path": "general/b", "body": "B"}]`},
				{Name: "continue", Type: verb.Boolean, Summary: "Apply the rest past a refused step."},
			},
			Mutates: true,
			Build:   b.build,
		}},
	}
}

type batcher struct {
	verbs []verb.Verb
}

func (b *batcher) build(args verb.Args) (verb.Work, error) {
	list, err := args.List("steps")
	if err != nil {
		return verb.Work{}, err
	}
	if len(list) == 0 {
		return verb.Work{}, obs.E(obs.BadRequest, "argument steps is required: a list of calls such as {\"verb\":\"note\",\"op\":\"write\",…}", nil)
	}
	if len(list) > MaxSteps {
		return verb.Work{}, obs.Ef(obs.BadRequest, nil, "argument steps may hold at most %d calls; send the rest in another batch", MaxSteps)
	}
	cont, err := args.Bool("continue")
	if err != nil {
		return verb.Work{}, err
	}
	steps := make([]step, len(list))
	for i, item := range list {
		raw, ok := item.(map[string]any)
		if !ok {
			return verb.Work{}, obs.Ef(obs.BadRequest, nil, "argument steps item %d must be an object such as {\"verb\":\"note\",\"op\":\"write\",…}", i+1)
		}
		steps[i] = b.step(raw)
	}
	r := &run{steps: steps, cont: cont}
	return verb.Work{
		Target: "batch of " + itoa(len(steps)),
		Run: func(ctx context.Context, tx *workspace.Tx) (answer.Answer, error) {
			return r.do(ctx, tx)
		},
		After: r.after,
	}, nil
}
