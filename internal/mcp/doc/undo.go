package doc

import (
	"context"
	"fmt"

	"github.com/rafritts/veratheon-tyrant/internal/grants"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/grantcheck"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

var undoOp = verb.Op{
	Name: "undo",
	Summary: "Take back your last change to a doc, as a new version: a revise, a description, a removal or its filing. " +
		"Refused if someone has changed it since. The librarian and above undo anyone's last change.",
	Mutates: true,
	Args: []verb.Arg{
		{Name: "path", Type: verb.String, Required: true, Summary: "The doc, or where a removed doc was."},
		declareArg,
	},
	Build: func(args verb.Args) (verb.Work, error) {
		path, err := needPath(args)
		if err != nil {
			return verb.Work{}, err
		}
		declare, err := optDeclare(args)
		if err != nil {
			return verb.Work{}, err
		}
		again := retry{op: "undo", pairs: []string{"path", path}}
		return verb.Work{Target: path, Run: func(ctx context.Context, tx *workspace.Tx) (answer.Answer, error) {
			return runUndo(ctx, tx, path, declare, again)
		}}, nil
	},
}

func runUndo(ctx context.Context, tx *workspace.Tx, path, declare string, again retry) (answer.Answer, error) {
	s, err := newSession(ctx, tx, declare, again)
	if err != nil {
		return answer.Answer{}, err
	}
	if r, err := grantcheck.Allow(ctx, tx, s.people, grants.Read, grants.Item(path)); err != nil || r != nil {
		return answer.Answer{Refusal: r}, err
	}
	cur, found, err := loadAny(ctx, tx, path)
	if err != nil {
		return answer.Answer{}, err
	}
	if !found {
		return noSuchDoc(ctx, s, path, func(c string) answer.Call { return answer.C("doc", "undo", "path", c) })
	}
	target, refusal, err := s.undoTarget(ctx, cur)
	if err != nil || refusal != nil {
		return derefAnswer(refusal), err
	}
	undone, err := store.DocVersion(ctx, tx.Conn, cur.ID, target)
	if err != nil {
		return answer.Answer{}, err
	}
	next := cur
	if target == 1 {
		next.Removed = true // taking back a filing removes the doc
	} else {
		prev, err := store.DocVersion(ctx, tx.Conn, cur.ID, target-1)
		if err != nil {
			return answer.Answer{}, err
		}
		next.Type, next.Size, next.SHA256, next.Description = prev.Type, prev.Size, prev.SHA256, prev.Description
		next.Text, next.HasText, next.TextNote, next.Removed = prev.Text, prev.HasText, prev.TextNote, prev.Removed
	}
	next.Event = store.DocUndo
	level := grants.Write
	if next.Removed != cur.Removed && target != 1 {
		level = grants.Manage
	}
	if r, err := grantcheck.Allow(ctx, tx, s.people, level, grants.Item(path)); err != nil || r != nil {
		return answer.Answer{Refusal: r}, err
	}
	if cur.Removed && !next.Removed {
		if taken, err := s.pathTaken(ctx, path, cur.ID); err != nil || taken != nil {
			return derefAnswer(taken), err
		}
	}
	changed := fmt.Sprintf("took back version %d (%s by %s %s)", target, eventWords(undone.Event), s.who(undone.Author), s.ago(undone.CreatedAt))
	c := change{op: "undo", changed: changed, newBytes: !next.Removed && next.SHA256 != cur.SHA256}
	if next.Removed {
		c.noRules = "none checked: a removal stores nothing new"
		c.changed += " · the doc is removed; every version and its bytes are kept"
	}
	return s.apply(ctx, c, next, cur.Version)
}

// undoTarget is the version undo takes back: the caller's own last change,
// refused if anyone has changed the doc since; for the librarian and above,
// the latest change, whoever made it.
func (s *session) undoTarget(ctx context.Context, cur store.Doc) (int, *answer.Answer, error) {
	tx := s.tx
	switch tx.Caller.Rank {
	case store.RankLibrarian, store.RankChiefOfStaff, store.RankHuman:
		return cur.Version, nil, nil
	}
	vs, err := store.DocVersions(ctx, tx.Conn, cur.ID, 0, cur.Version)
	if err != nil {
		return 0, nil, err
	}
	mine := 0
	for _, v := range vs {
		if v.Author == tx.Caller.ID {
			mine = v.Version
		}
	}
	if mine == 0 {
		fix := answer.C("doc", "history", "path", cur.Path)
		return 0, &answer.Answer{Refusal: &answer.Refusal{Code: obs.NotFound, Fix: &fix, Why: fmt.Sprintf(
			"You have made no change to %s, so there is nothing of yours to undo. Only the librarian and above undo another bot's change.", cur.Path)}}, nil
	}
	if mine == cur.Version {
		return mine, nil, nil
	}
	since, err := s.sinceText(ctx, cur, mine)
	if err != nil {
		return 0, nil, err
	}
	r := &answer.Refusal{Code: obs.Conflict, Why: fmt.Sprintf(
		"Your last change to %s was version %d, but %s changed it since. Undo takes back only a change nobody has built on, so nothing was changed. "+
			"To bring back the doc as it was before your change, overwriting what came after, use restore.", cur.Path, mine, since)}
	a := &answer.Answer{Refusal: r}
	if !cur.Removed && mine > 1 && tx.May(grants.Write, grants.Item(cur.Path)) {
		fix := answer.C("doc", "restore", "path", cur.Path, "version", itoa(mine-1))
		r.Fix = &fix
	}
	a.Next = append(a.Next, answer.C("doc", "history", "path", cur.Path))
	return 0, a, nil
}
