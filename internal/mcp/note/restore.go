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

var restoreOp = verb.Op{
	Name:    "restore",
	Summary: "Make a past version of a note current again, as a new version. Also brings back a removed note.",
	Mutates: true,
	Args: []verb.Arg{
		{Name: "path", Type: verb.String, Required: true, Summary: "The note, or where a removed note was."},
		{Name: "version", Type: verb.Integer, Required: true, Summary: "The version to bring back."},
		declareArg,
	},
	Build: buildRestore,
}

func buildRestore(args verb.Args) (verb.Work, error) {
	path, err := args.Need("path")
	if err != nil {
		return verb.Work{}, err
	}
	if path, err = itempath.Clean("path", path); err != nil {
		return verb.Work{}, err
	}
	version, err := args.Int("version", 0)
	if err != nil {
		return verb.Work{}, err
	}
	if version < 1 {
		return verb.Work{}, obs.E(obs.BadRequest, "argument version is required: the version to bring back", nil)
	}
	declare, err := declareFrom(args)
	if err != nil {
		return verb.Work{}, err
	}
	again := retry{op: "restore", pairs: []string{"path", path, "version", itoa(version)}}
	return verb.Work{Target: path, Run: func(ctx context.Context, tx *workspace.Tx) (answer.Answer, error) {
		return runRestore(ctx, tx, path, version, declare, again)
	}}, nil
}

func runRestore(ctx context.Context, tx *workspace.Tx, path string, version int, declare string, again retry) (a answer.Answer, err error) {
	s, err := newSession(ctx, tx, declare, again)
	if err != nil {
		return answer.Answer{}, err
	}
	defer func() { a, err = s.touched(a, err) }()
	cur, found, err := load(ctx, tx, path)
	if err != nil {
		return answer.Answer{}, err
	}
	if !found {
		return s.bringBack(ctx, path, version)
	}
	if r, err := grantcheck.Allow(ctx, tx, s.people, grants.Write, grants.Item(path)); err != nil || r != nil {
		return answer.Answer{Refusal: r}, err
	}
	if version > cur.Version {
		return badVersion(path, version, cur.Version), nil
	}
	old, err := store.NoteVersion(ctx, tx.Conn, cur.ID, version)
	if err != nil {
		return answer.Answer{}, err
	}
	if old.Body == cur.Body && old.Title == cur.Title {
		return answer.Answer{
			Body: fmt.Sprintf("Version %d of %s already reads exactly like the current version %d. Nothing was changed.", version, path, cur.Version),
			Next: []answer.Call{answer.C("note", "status", "path", path), answer.LookAt(itempath.FolderOf(path))},
		}, nil
	}
	next := cur
	next.Title, next.Body = old.Title, old.Body
	prefix := fmt.Sprintf("brought back version %d (made by %s %s) · ", version, s.people.Who(tx, old.Author), answer.Ago(tx.Now, old.CreatedAt))
	return s.saveVersion(ctx, "restore", store.EventRestore, cur, next, prefix, nil)
}

// bringBack restores a removed note at path. Bringing a note back is the
// reverse of removing it, so it needs manage, as removing does.
func (s *session) bringBack(ctx context.Context, path string, version int) (answer.Answer, error) {
	tx := s.tx
	gone, err := store.RemovedNoteByPath(ctx, tx.Conn, path)
	if obs.CodeOf(err) == obs.NotFound {
		return noSuchNote(ctx, tx, s.gate, path, func(c string) answer.Call {
			return answer.C("note", "restore", "path", c, "version", itoa(version))
		})
	}
	if err != nil {
		return answer.Answer{}, err
	}
	if r, err := grantcheck.Allow(ctx, tx, s.people, grants.Manage, grants.Item(path)); err != nil || r != nil {
		return answer.Answer{Refusal: r}, err
	}
	if version > gone.Version {
		return badVersion(path, version, gone.Version), nil
	}
	old, err := store.NoteVersion(ctx, tx.Conn, gone.ID, version)
	if err != nil {
		return answer.Answer{}, err
	}
	next := gone
	next.Title, next.Body, next.Removed = old.Title, old.Body, false
	prefix := fmt.Sprintf("brought back the removed note, as version %d read (made by %s %s) · ", version, s.people.Who(tx, old.Author), answer.Ago(tx.Now, old.CreatedAt))
	return s.setStateWith(ctx, "restore", store.EventRestore, gone, next, prefix, nil)
}

// setStateWith stores a version that removes a note or brings one back,
// if the Rules that apply allow it (a removal stores nothing new, so none
// are checked), and reports it with the extra checks.
func (s *session) setStateWith(ctx context.Context, op, event string, cur, next store.Note, prefix string, extra answer.Checks) (answer.Answer, error) {
	next.Author, next.Event, next.Why = s.tx.Caller.ID, event, s.tx.Why
	before := cur
	c := change{op: op, before: &before, extra: extra}
	save := func(n store.Note) (store.Note, error) {
		return store.SetNoteState(ctx, s.tx.Conn, n, cur.Version, s.tx.Now)
	}
	if next.Removed {
		c.changed = prefix + "hidden from reads, lists and references; every version is kept"
		saved, err := save(next)
		if err != nil {
			return answer.Answer{}, err
		}
		return c.report(ctx, s, saved, proposal{next: next}, verdict{none: "none checked: a removal stores nothing new"})
	}
	added, removed := lineCounts(cur.Body, next.Body)
	c.changed = prefix + countsText(added, removed)
	p, err := s.propose(ctx, next, nil)
	if err != nil {
		return answer.Answer{}, err
	}
	return s.commit(ctx, c, p, save)
}
