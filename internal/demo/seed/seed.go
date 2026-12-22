// Package seed fills a new demo workspace with a small sample team's
// content (content.go), so the bots can try search, tables and queues at
// once (ARCHITECTURE.md section 9, "Demo workspaces"). Every write is an
// ordinary verb op run as veratheon-service through the same guarded
// workspace service a bot's call goes through, as the support records are,
// so the workspace's history shows Veratheon placing the sample. Nothing
// here starts the demo's clock: only a bot's call does.
package seed

import (
	"context"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// Doer runs an op against a workspace: the guarded workspace service.
type Doer interface {
	Do(ctx context.Context, req workspace.Request, op workspace.Op) answer.Answer
}

// Seeder places the sample team in a workspace.
type Seeder struct {
	Verbs   []verb.Verb // at least library, record and note
	Service Doer
}

const why = "Veratheon's sample team for this demo"

// step is one op of the sample.
type step struct {
	verb string
	args map[string]any
}

func steps() []step {
	out := []step{
		{"library", map[string]any{"op": "area", "name": areaName, "purpose": areaPurpose, "prefix": areaPrefix}},
		{"record", map[string]any{"op": "sql", "sql": tableSQL}},
		{"record", map[string]any{"op": "describe", "table": tableName, "description": tableDescription}},
		{"record", map[string]any{"op": "sql", "sql": rowsSQL}},
	}
	for _, n := range notes {
		out = append(out, step{"note", map[string]any{"op": "write", "path": n.path, "title": n.title, "body": n.body}})
	}
	return out
}

// Seed places the sample in the workspace, which must have its file. A
// refused step stops it; what was placed stays.
func (s Seeder) Seed(ctx context.Context, workspaceID string) error {
	for _, st := range steps() {
		if err := s.run(ctx, workspaceID, st); err != nil {
			return err
		}
	}
	return nil
}

func (s Seeder) run(ctx context.Context, workspaceID string, st step) error {
	var v verb.Verb
	for _, x := range s.Verbs {
		if x.Name == st.verb {
			v = x
		}
	}
	opName, _ := st.args["op"].(string)
	op, ok := v.Find(opName)
	if !ok {
		return obs.E(obs.Internal, "demo seed names an op that does not exist", nil)
	}
	args := verb.Args{}
	for k, val := range st.args {
		if k != "op" {
			args[k] = val
		}
	}
	work, err := op.Build(args)
	if err != nil {
		return obs.E(obs.Internal, "build a demo seed op", err)
	}
	a := s.Service.Do(ctx, workspace.Request{
		WorkspaceID: workspaceID, Credential: workspace.Credential{Service: true},
		Verb: v.Name, Op: op.Name, RequestID: obs.NewRequestID(), Why: why, Target: work.Target,
	}, verb.WorkspaceOp(v, op, work))
	if a.Refused() {
		code := a.Code()
		if !code.Failure() && !code.Retryable() {
			// The sample is Veratheon's own: a refusal of it is a defect.
			code = obs.Internal
		}
		return obs.E(code, "demo seed step "+v.Name+" "+op.Name+" refused: "+string(a.Code()), nil)
	}
	return nil
}
