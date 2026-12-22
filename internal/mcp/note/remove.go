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
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

var removeOp = verb.Op{
	Name:    "remove",
	Summary: "Remove a note (needs manage, and based_on the version you read). It is hidden, not destroyed: note op=restore brings it back.",
	Mutates: true,
	Args: []verb.Arg{
		{Name: "path", Type: verb.String, Required: true, Summary: "The note to remove."},
		{Name: "based_on", Type: verb.Integer, Required: true, Summary: "The version you read. If the note has changed since, nothing is removed."},
	},
	Build: buildRemove,
}

func buildRemove(args verb.Args) (verb.Work, error) {
	path, err := args.Need("path")
	if err != nil {
		return verb.Work{}, err
	}
	if path, err = itempath.Clean("path", path); err != nil {
		return verb.Work{}, err
	}
	basedOn, err := args.Int("based_on", 0)
	if err != nil {
		return verb.Work{}, err
	}
	if basedOn < 1 {
		return verb.Work{}, obs.E(obs.BadRequest, "argument based_on is required: the version you read", nil)
	}
	return verb.Work{Target: path, Run: func(ctx context.Context, tx *workspace.Tx) (answer.Answer, error) {
		return runRemove(ctx, tx, path, basedOn)
	}}, nil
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
		return noSuchNote(ctx, tx, s.gate, path, func(c string) answer.Call { return answer.C("note", "status", "path", c) })
	}
	if refusal, err := s.notMovedOn(ctx, cur, basedOn, "removed"); err != nil || refusal != nil {
		return derefAnswer(refusal), err
	}
	by, err := s.referrersOf(ctx, path, cur.ID)
	if err != nil {
		return answer.Answer{}, err
	}
	next := cur
	next.Removed = true
	return s.setStateWith(ctx, "remove", store.EventRemove, cur, next, "removed · ",
		answer.Checks{"references to it: " + by.gone(path)})
}

// notMovedOn refuses a change that needs based_on when the note is no
// longer at that version. what is the past participle of the change:
// "removed", "moved".
func (s *session) notMovedOn(ctx context.Context, cur store.Note, basedOn int, what string) (*answer.Answer, error) {
	if basedOn == cur.Version {
		return nil, nil
	}
	if basedOn > cur.Version {
		a := badVersion(cur.Path, basedOn, cur.Version)
		return &a, nil
	}
	since, err := sinceText(ctx, s.tx, s.people, cur.ID, basedOn)
	if err != nil {
		return nil, err
	}
	fix := answer.C("note", "diff", "path", cur.Path, "from", itoa(basedOn), "to", itoa(cur.Version))
	return &answer.Answer{
		Refusal: &answer.Refusal{Code: obs.Conflict, Fix: &fix, Why: fmt.Sprintf(
			"You read version %d, but the note is now at version %d: %s changed it since. Nothing was %s; see what changed, then send based_on=%d.",
			basedOn, cur.Version, trimComma(since), what, cur.Version)},
		Next: []answer.Call{answer.C("note", "read", "path", cur.Path)},
	}, nil
}

func trimComma(s string) string {
	if n := len(s); n > 0 && s[n-1] == ',' {
		return s[:n-1]
	}
	return s
}

func derefAnswer(a *answer.Answer) answer.Answer {
	if a == nil {
		return answer.Answer{}
	}
	return *a
}
