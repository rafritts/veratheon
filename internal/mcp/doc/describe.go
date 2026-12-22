package doc

import (
	"context"
	"fmt"

	"github.com/rafritts/veratheon-tyrant/internal/grants"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/grantcheck"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/itempath"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/rules"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

var describeOp = verb.Op{
	Name:    "describe",
	Summary: "Set what a doc is, in a sentence or two, as a new version with the same bytes. No based_on needed.",
	Mutates: true,
	Args: []verb.Arg{
		pathArg,
		{Name: "description", Type: verb.String, Required: true, Summary: "What the doc is. Shown first when it is read. At most 2000 bytes.", Example: "The signed Q3 contract with Acme."},
		declareArg,
	},
	Build: func(args verb.Args) (verb.Work, error) {
		path, err := needPath(args)
		if err != nil {
			return verb.Work{}, err
		}
		desc, _, err := optDescription(args)
		if err != nil {
			return verb.Work{}, err
		}
		if desc == "" {
			return verb.Work{}, obs.E(obs.BadRequest, "argument description is required: what the doc is", nil)
		}
		declare, err := optDeclare(args)
		if err != nil {
			return verb.Work{}, err
		}
		again := retry{op: "describe", pairs: []string{"path", path, "description", desc}, argFor: map[string]string{rules.FixTitle: "description"}}
		return verb.Work{Target: path, Run: func(ctx context.Context, tx *workspace.Tx) (answer.Answer, error) {
			return runDescribe(ctx, tx, path, desc, declare, again)
		}}, nil
	},
}

func runDescribe(ctx context.Context, tx *workspace.Tx, path, desc, declare string, again retry) (a answer.Answer, err error) {
	s, err := newSession(ctx, tx, declare, again)
	if err != nil {
		return answer.Answer{}, err
	}
	defer func() { a, err = s.touched(a, err) }()
	if r, err := grantcheck.Allow(ctx, tx, s.people, grants.Write, grants.Item(path)); err != nil || r != nil {
		return answer.Answer{Refusal: r}, err
	}
	cur, found, err := load(ctx, tx, path)
	if err != nil {
		return answer.Answer{}, err
	}
	if !found {
		return noSuchDoc(ctx, s, path, func(c string) answer.Call {
			return answer.C("doc", "describe", "path", c, "description", desc)
		})
	}
	if cur.Description == desc {
		return answer.Answer{
			Body: fmt.Sprintf("Doc %s already has exactly this description (version %d). Nothing was changed.", path, cur.Version),
			Next: []answer.Call{answer.C("doc", "status", "path", path), answer.LookAt(itempath.FolderOf(path))},
		}, nil
	}
	next := cur
	next.Description, next.Event = desc, store.DocDescribe
	changed := "description set · bytes unchanged"
	if cur.Description != "" {
		changed = fmt.Sprintf("description replaced (was %q) · bytes unchanged", answer.Clip(cur.Description, 80))
	}
	return s.apply(ctx, change{op: "describe", changed: changed}, next, cur.Version)
}
