// Package server provides transport-free MCP verb argument validation,
// typo-aware refusal hints, op=help rendering, and batch step construction
// shared by internal/mcp/unified and internal/mcp/batch.
package server

import (
	"context"
	"fmt"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// BuiltCall is a workspace verb call whose op, aliases, argument names,
// universal options, and Work have been validated.
type BuiltCall struct {
	Op        verb.Op
	Work      verb.Work
	PAT       string
	RequestID string
	DryRun    bool
	Why       string
}

// Help renders `<verb> op=help` (including `about=<op>` and budgeted indexes).
func Help(v verb.Verb, raw map[string]any) (answer.Answer, error) {
	return help(v, raw)
}

// BuildCall validates opName and raw arguments against v and builds its Work.
// A non-nil answer is the formatted refusal to return to the caller.
func BuildCall(v verb.Verb, opName string, raw map[string]any, others map[string]verb.Verb) (BuiltCall, *answer.Answer, error) {
	b, refusal, err := build(v, opName, raw, func(string) {}, others)
	if refusal != nil {
		return BuiltCall{}, refusal, err
	}
	return BuiltCall{
		Op:        b.op,
		Work:      b.work,
		PAT:       b.u.pat,
		RequestID: b.u.requestID,
		DryRun:    b.u.dryRun,
		Why:       b.u.why,
	}, nil, nil
}

// built is an internal validated call before exposing BuiltCall or Step.
type built struct {
	op   verb.Op
	work verb.Work
	u    universals
	args verb.Args
}

func (b built) run(v verb.Verb) func(context.Context, *workspace.Tx) (answer.Answer, error) {
	return verb.Gated(v, b.op, b.work.Run)
}

// build finds the op, resolves aliases, refuses unknown and mistyped
// arguments, and calls op.Build.
func build(v verb.Verb, opName string, raw map[string]any, setOp func(string), others map[string]verb.Verb) (built, *answer.Answer, error) {
	fail := func(a answer.Answer, err error) (built, *answer.Answer, error) { return built{}, &a, err }
	op, found := v.Find(opName)
	if !found {
		setOp("unknown")
		return fail(unknownOp(v, opName))
	}
	setOp(op.Name)
	verb.Args(raw).Unalias(op)
	verb.Args(raw).Lists(op.Args)
	if unknown := verb.Args(raw).Unknown(op.Args); len(unknown) > 0 {
		return fail(unknownArgs(v, op, raw, unknown, others))
	}
	u, err := universal(raw)
	if err != nil {
		return fail(badArgument(v, op, raw, err))
	}
	args := verb.Args{}
	for k, val := range raw {
		if k != "op" && !isUniversal(k) {
			args[k] = val
		}
	}
	work, err := op.Build(args)
	if err != nil {
		if obs.CodeOf(err) == obs.BadCredential {
			return fail(refuse(err, notACode, nil))
		}
		return fail(badArgument(v, op, raw, err))
	}
	return built{op: op, work: work, u: u, args: args}, nil, nil
}

// Step is one call of a batch, checked and built with the same op lookup,
// argument validation, Build, and rank gate as a standalone call.
type Step struct {
	Verb, Op string
	Mutates  bool
	Target   string
	Why      string
	Run      func(context.Context, *workspace.Tx) (answer.Answer, error)
	After    func(context.Context)
}

// BuildStep builds one step from {verb, op, ...args}.
func BuildStep(verbs []verb.Verb, raw map[string]any) (Step, *answer.Answer) {
	name, _ := raw["verb"].(string)
	var v verb.Verb
	found := false
	for _, x := range verbs {
		if x.Name == name {
			v, found = x, true
		}
	}
	if !found {
		a, _ := refuse(obs.E(obs.BadRequest, "unknown verb in a step", nil),
			fmt.Sprintf("A step names a verb with verb=; %q is not one a step can run.", scrub(name)), nil)
		return Step{}, &a
	}
	args := map[string]any{}
	for k, val := range raw {
		switch k {
		case "verb":
		case "pat", "request_id", "dry_run":
			a, _ := refuse(obs.E(obs.BadRequest, "whole-call argument in a step", nil),
				"A step may not carry "+k+": it belongs to the batch call itself and applies to every step.", nil)
			return Step{}, &a
		default:
			args[k] = val
		}
	}
	opName, ok := args["op"].(string)
	if _, sent := args["op"]; sent && !ok {
		a, _ := refuse(obs.E(obs.BadRequest, "op is not a string", nil), "The op argument must be a string.", &answer.Call{Verb: v.Name, Op: helpOp})
		return Step{}, &a
	}
	if opName == helpOp {
		a, _ := refuse(obs.E(obs.BadRequest, "help in a step", nil), "op=help is not a step; send it on its own.", &answer.Call{Verb: v.Name, Op: helpOp})
		return Step{}, &a
	}
	others := make(map[string]verb.Verb, len(verbs))
	for _, x := range verbs {
		others[x.Name] = x
	}
	b, refusal, _ := build(v, opName, args, func(string) {}, others)
	if refusal != nil {
		return Step{}, refusal
	}
	if b.work.Wait > 0 {
		a, _ := refuse(obs.E(obs.BadRequest, "waiting op in a step", nil),
			v.Name+" op="+b.op.Name+" wait= cannot be part of a batch, which answers at once; send the call on its own.", nil)
		return Step{}, &a
	}
	if b.op.Redeems {
		a, _ := refuse(obs.E(obs.BadRequest, "redeeming op in a step", nil),
			v.Name+" op="+b.op.Name+" spends a one-time code and cannot be part of a batch; send it on its own.", nil)
		return Step{}, &a
	}
	return Step{Verb: v.Name, Op: b.op.Name, Mutates: b.op.Mutates || b.work.Mutates, Target: b.work.Target,
		Why: b.u.why, Run: b.run(v), After: b.work.After}, nil
}
