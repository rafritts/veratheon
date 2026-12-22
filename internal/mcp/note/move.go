package note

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

var moveOp = verb.Op{
	Name:    "move",
	Summary: "Move or rename a note (needs manage where it is, write where it goes, and based_on). Notes that refer to the old path are rewritten to the new one.",
	Mutates: true,
	Args: []verb.Arg{
		{Name: "path", Type: verb.String, Required: true, Summary: "The note to move."},
		{Name: "to", Type: verb.String, Required: true, Summary: "Its new path, such as finance/archive/q3-summary: letters, digits, - _ . and /, at most 512 bytes.", Example: "general/archive/plan"},
		{Name: "based_on", Type: verb.Integer, Required: true, Summary: "The version you read. If the note has changed since, nothing is moved."},
		declareArg,
	},
	Build: buildMove,
}

func buildMove(args verb.Args) (verb.Work, error) {
	path, err := args.Need("path")
	if err != nil {
		return verb.Work{}, err
	}
	if path, err = itempath.Clean("path", path); err != nil {
		return verb.Work{}, err
	}
	to, err := args.Need("to")
	if err != nil {
		return verb.Work{}, err
	}
	if to, err = itempath.Clean("to", to); err != nil {
		return verb.Work{}, err
	}
	if to == path {
		return verb.Work{}, obs.E(obs.BadRequest, "argument to is the note's own path", nil)
	}
	basedOn, err := args.Int("based_on", 0)
	if err != nil {
		return verb.Work{}, err
	}
	if basedOn < 1 {
		return verb.Work{}, obs.E(obs.BadRequest, "argument based_on is required: the version you read", nil)
	}
	declare, err := declareFrom(args)
	if err != nil {
		return verb.Work{}, err
	}
	again := retry{op: "move", pairs: []string{"path", path, "to", to, "based_on", itoa(basedOn)},
		argFor: map[string]string{rules.FixPath: "to"}}
	return verb.Work{Target: path, Run: func(ctx context.Context, tx *workspace.Tx) (answer.Answer, error) {
		return runMove(ctx, tx, path, to, basedOn, declare, again)
	}}, nil
}

func runMove(ctx context.Context, tx *workspace.Tx, path, to string, basedOn int, declare string, again retry) (a answer.Answer, err error) {
	s, err := newSession(ctx, tx, declare, again)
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
		return noSuchNote(ctx, tx, s.gate, path, func(c string) answer.Call {
			return answer.C("note", "move", "path", c, "to", to, "based_on", itoa(basedOn))
		})
	}
	if r, err := grantcheck.Allow(ctx, tx, s.people, grants.Write, grants.Item(to)); err != nil || r != nil {
		return answer.Answer{Refusal: r}, err
	}
	if refusal, err := s.notMovedOn(ctx, cur, basedOn, "moved"); err != nil || refusal != nil {
		return derefAnswer(refusal), err
	}
	if taken, err := s.pathTaken(ctx, to, cur.ID); err != nil || taken != nil {
		return derefAnswer(taken), err
	}
	next := cur
	next.Path, next.Author, next.Event, next.Why = to, tx.Caller.ID, store.EventMove, tx.Why
	p, err := s.propose(ctx, next, nil)
	if err != nil {
		return answer.Answer{}, err
	}
	before := cur
	c := change{op: "move", before: &before, changed: fmt.Sprintf("moved from %s to %s · text unchanged", path, to)}
	return s.commit(ctx, c, p, func(n store.Note) (store.Note, error) {
		return store.UpdateNote(ctx, tx.Conn, n, cur.Version, tx.Now)
	})
}

// pathTaken refuses a move or a return to a path another live note holds.
func (s *session) pathTaken(ctx context.Context, path string, self int64) (*answer.Answer, error) {
	other, found, err := load(ctx, s.tx, path)
	if err != nil || !found || other.ID == self {
		return nil, err
	}
	r := &answer.Refusal{Code: obs.Conflict, Why: fmt.Sprintf(
		"A note already exists at %s (version %d, last changed by %s %s). Nothing was changed; choose another path.",
		path, other.Version, s.people.Who(s.tx, other.Author), answer.Ago(s.tx.Now, other.UpdatedAt))}
	if ok, err := s.gate.Readable(path); err != nil {
		return nil, err
	} else if ok {
		fix := answer.C("note", "status", "path", path)
		r.Fix = &fix
	}
	return &answer.Answer{Refusal: r}, nil
}
