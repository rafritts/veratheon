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

var undoOp = verb.Op{
	Name: "undo",
	Summary: "Take back your last change to a note, as a new version: an edit, a write, a move, a removal or the note's creation. " +
		"Refused if someone has changed it since. The librarian and above undo anyone's last change. load=<id> takes back a whole note op=load.",
	Mutates: true,
	Example: []string{"path", "general/plan"},
	Args: []verb.Arg{
		{Name: "path", Type: verb.String, Summary: "The note, or where a removed note was."},
		{Name: "load", Type: verb.Integer, Summary: "Instead of path: the id of a note op=load, from its undo line, to remove every note it filed."},
		declareArg,
	},
	Build: buildUndo,
}

func buildUndo(args verb.Args) (verb.Work, error) {
	if args.Has("load") {
		if args.Has("path") {
			return verb.Work{}, obs.E(obs.BadRequest, "argument path or load, not both: load takes back a whole note op=load", nil)
		}
		return buildUndoLoad(args)
	}
	path, err := args.Need("path")
	if err != nil {
		return verb.Work{}, obs.E(obs.BadRequest, "argument path is required: the note to undo (or load=<id> for a whole note op=load)", nil)
	}
	if path, err = itempath.Clean("path", path); err != nil {
		return verb.Work{}, err
	}
	declare, err := declareFrom(args)
	if err != nil {
		return verb.Work{}, err
	}
	again := retry{op: "undo", pairs: []string{"path", path}}
	return verb.Work{Target: path, Run: func(ctx context.Context, tx *workspace.Tx) (answer.Answer, error) {
		return runUndo(ctx, tx, path, declare, again)
	}}, nil
}

func runUndo(ctx context.Context, tx *workspace.Tx, path, declare string, again retry) (answer.Answer, error) {
	s, err := newSession(ctx, tx, declare, again)
	if err != nil {
		return answer.Answer{}, err
	}
	cur, found, err := loadAny(ctx, tx, path)
	if err != nil {
		return answer.Answer{}, err
	}
	if !found {
		return noSuchNote(ctx, tx, s.gate, path, func(c string) answer.Call { return answer.C("note", "undo", "path", c) })
	}
	if r, err := grantcheck.Allow(ctx, tx, s.people, grants.Read, grants.Item(path)); err != nil || r != nil {
		return answer.Answer{Refusal: r}, err
	}
	target, refusal, err := s.undoTarget(ctx, cur)
	if err != nil || refusal != nil {
		return derefAnswer(refusal), err
	}
	undone, err := store.NoteVersion(ctx, tx.Conn, cur.ID, target)
	if err != nil {
		return answer.Answer{}, err
	}
	next := cur
	if target == 1 {
		next.Removed = true // taking back a creation removes the note
	} else {
		prev, err := store.NoteVersion(ctx, tx.Conn, cur.ID, target-1)
		if err != nil {
			return answer.Answer{}, err
		}
		next.Path, next.Title, next.Body, next.Removed = prev.Path, prev.Title, prev.Body, prev.Removed
	}
	if r, err := s.mayUndo(ctx, cur, next, target); err != nil || r != nil {
		return derefAnswer(r), err
	}
	prefix := fmt.Sprintf("took back version %d (%s by %s %s) · ", target, eventWords(undone.Event), s.people.Who(tx, undone.Author), answer.Ago(tx.Now, undone.CreatedAt))
	if next.Removed != cur.Removed {
		return s.setStateWith(ctx, "undo", store.EventUndo, cur, next, prefix, nil)
	}
	if next.Path != cur.Path {
		prefix += "moved back from " + cur.Path + " to " + next.Path + " · "
	}
	return s.saveVersion(ctx, "undo", store.EventUndo, cur, next, prefix, nil)
}

// undoTarget is the version undo takes back: the caller's own last change,
// refused if anyone has changed the note since; for the librarian and
// above, the latest change, whoever made it.
func (s *session) undoTarget(ctx context.Context, cur store.Note) (int, *answer.Answer, error) {
	tx := s.tx
	switch tx.Caller.Rank {
	case store.RankLibrarian, store.RankChiefOfStaff, store.RankHuman:
		return cur.Version, nil, nil
	}
	vs, err := store.NoteVersions(ctx, tx.Conn, cur.ID, 0, cur.Version)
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
		fix := answer.C("note", "history", "path", cur.Path)
		return 0, &answer.Answer{Refusal: &answer.Refusal{Code: obs.NotFound, Fix: &fix, Why: fmt.Sprintf(
			"You have made no change to %s, so there is nothing of yours to undo. Only the librarian and above undo another bot's change.", cur.Path)}}, nil
	}
	if mine == cur.Version {
		return mine, nil, nil
	}
	since, err := sinceText(ctx, tx, s.people, cur.ID, mine)
	if err != nil {
		return 0, nil, err
	}
	r := &answer.Refusal{Code: obs.Conflict, Why: fmt.Sprintf(
		"Your last change to %s was version %d, but %s changed it since. Undo takes back only a change nobody has built on, so nothing was changed. "+
			"To bring back the note as it was before your change, overwriting what came after, use restore.",
		cur.Path, mine, trimComma(since))}
	a := &answer.Answer{Refusal: r}
	if !cur.Removed && tx.May(grants.Write, grants.Item(cur.Path)) {
		if mine > 1 {
			fix := answer.C("note", "restore", "path", cur.Path, "version", itoa(mine-1))
			r.Fix = &fix
		}
		a.Next = append(a.Next, answer.C("note", "diff", "path", cur.Path, "from", itoa(mine), "to", itoa(cur.Version)))
	}
	a.Next = append(a.Next, answer.C("note", "history", "path", cur.Path))
	return 0, a, nil
}

// mayUndo checks the Grants the reversal needs: write for a change of
// text, manage where it is and write where it goes for a move, manage for
// a removal or a return; and that a path it returns to is free. Taking
// back one's own creation needs only write: it is the author's undo.
func (s *session) mayUndo(ctx context.Context, cur, next store.Note, target int) (*answer.Answer, error) {
	need := func(level grants.Level, path string) (*answer.Answer, error) {
		r, err := grantcheck.Allow(ctx, s.tx, s.people, level, grants.Item(path))
		if err != nil || r == nil {
			return nil, err
		}
		return &answer.Answer{Refusal: r}, nil
	}
	switch {
	case target == 1:
		return need(grants.Write, cur.Path)
	case next.Removed != cur.Removed:
		if a, err := need(grants.Manage, cur.Path); err != nil || a != nil {
			return a, err
		}
	case next.Path != cur.Path:
		if a, err := need(grants.Manage, cur.Path); err != nil || a != nil {
			return a, err
		}
		if a, err := need(grants.Write, next.Path); err != nil || a != nil {
			return a, err
		}
	default:
		return need(grants.Write, cur.Path)
	}
	if next.Removed {
		return nil, nil
	}
	return s.pathTaken(ctx, next.Path, cur.ID)
}

// eventWords names the kind of change a version was, for a bot to read.
func eventWords(event string) string {
	switch event {
	case store.EventCreate:
		return "created"
	case store.EventEdit:
		return "edited"
	case store.EventRestore:
		return "restored"
	case store.EventMove:
		return "moved"
	case store.EventRemove:
		return "removed"
	case store.EventUndo:
		return "undo"
	}
	return "written"
}
