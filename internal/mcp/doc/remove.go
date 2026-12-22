package doc

import (
	"context"

	"github.com/rafritts/veratheon-tyrant/internal/grants"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/grantcheck"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

var removeOp = verb.Op{
	Name:    "remove",
	Summary: "Remove a doc (needs manage, and based_on the version you read). It is hidden, not destroyed: every version and its bytes are kept, and doc op=restore brings it back.",
	Mutates: true,
	Args:    []verb.Arg{pathArg, basedOnArg},
	Build: func(args verb.Args) (verb.Work, error) {
		path, err := needPath(args)
		if err != nil {
			return verb.Work{}, err
		}
		basedOn, err := needBasedOn(args)
		if err != nil {
			return verb.Work{}, err
		}
		return verb.Work{Target: path, Run: func(ctx context.Context, tx *workspace.Tx) (answer.Answer, error) {
			return runRemove(ctx, tx, path, basedOn)
		}}, nil
	},
}

func runRemove(ctx context.Context, tx *workspace.Tx, path string, basedOn int) (a answer.Answer, err error) {
	s, err := newSession(ctx, tx, "", retry{})
	if err != nil {
		return answer.Answer{}, err
	}
	defer func() { a, err = s.touched(a, err) }()
	if r, err := grantcheck.Allow(ctx, tx, s.people, grants.Manage, grants.Item(path)); err != nil || r != nil {
		return answer.Answer{Refusal: r}, err
	}
	cur, found, err := load(ctx, tx, path)
	if err != nil {
		return answer.Answer{}, err
	}
	if !found {
		return noSuchDoc(ctx, s, path, func(c string) answer.Call { return answer.C("doc", "status", "path", c) })
	}
	if moved, err := s.movedOn(ctx, cur, basedOn, "removed"); err != nil || moved != nil {
		return derefAnswer(moved), err
	}
	next := cur
	next.Removed, next.Event = true, store.DocRemove
	return s.apply(ctx, change{op: "remove", noRules: "none checked: a removal stores nothing new",
		changed: "removed · hidden from reads and lists; every version and its bytes are kept"}, next, cur.Version)
}
