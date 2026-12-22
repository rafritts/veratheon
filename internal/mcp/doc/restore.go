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
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

var restoreOp = verb.Op{
	Name:    "restore",
	Summary: "Make a past version of a doc current again, as a new version: its bytes, type and description. Also brings back a removed doc.",
	Mutates: true,
	Args: []verb.Arg{
		{Name: "path", Type: verb.String, Required: true, Summary: "The doc, or where a removed doc was."},
		{Name: "version", Type: verb.Integer, Required: true, Summary: "The version to bring back."},
		declareArg,
	},
	Build: func(args verb.Args) (verb.Work, error) {
		path, err := needPath(args)
		if err != nil {
			return verb.Work{}, err
		}
		version, err := args.Int("version", 0)
		if err != nil {
			return verb.Work{}, err
		}
		if version < 1 {
			return verb.Work{}, obs.E(obs.BadRequest, "argument version is required: the version to bring back", nil)
		}
		declare, err := optDeclare(args)
		if err != nil {
			return verb.Work{}, err
		}
		again := retry{op: "restore", pairs: []string{"path", path, "version", itoa(version)}}
		return verb.Work{Target: path, Run: func(ctx context.Context, tx *workspace.Tx) (answer.Answer, error) {
			return runRestore(ctx, tx, path, version, declare, again)
		}}, nil
	},
}

func runRestore(ctx context.Context, tx *workspace.Tx, path string, version int, declare string, again retry) (a answer.Answer, err error) {
	s, err := newSession(ctx, tx, declare, again)
	if err != nil {
		return answer.Answer{}, err
	}
	defer func() { a, err = s.touched(a, err) }()
	cur, found, err := loadAny(ctx, tx, path)
	if err != nil {
		return answer.Answer{}, err
	}
	if !found {
		return noSuchDoc(ctx, s, path, func(c string) answer.Call {
			return answer.C("doc", "restore", "path", c, "version", itoa(version))
		})
	}
	// Bringing a doc back reverses a removal, so it needs manage, as the
	// removal did; otherwise a restore is a write.
	level := grants.Write
	if cur.Removed {
		level = grants.Manage
	}
	if r, err := grantcheck.Allow(ctx, tx, s.people, level, grants.Item(path)); err != nil || r != nil {
		return answer.Answer{Refusal: r}, err
	}
	if version > cur.Version {
		return badVersion(path, version, cur.Version), nil
	}
	old, err := store.DocVersion(ctx, tx.Conn, cur.ID, version)
	if err != nil {
		return answer.Answer{}, err
	}
	if old.Removed {
		return badVersion(path, version, cur.Version), nil
	}
	if !cur.Removed && old.SHA256 == cur.SHA256 && old.Description == cur.Description && old.Type == cur.Type {
		return answer.Answer{
			Body: fmt.Sprintf("Version %d of %s is exactly the current version %d: the same bytes and description. Nothing was changed.", version, path, cur.Version),
			Next: []answer.Call{answer.C("doc", "status", "path", path), answer.LookAt(itempath.FolderOf(path))},
		}, nil
	}
	if cur.Removed {
		if taken, err := s.pathTaken(ctx, path, cur.ID); err != nil || taken != nil {
			return derefAnswer(taken), err
		}
	}
	next := cur
	next.Type, next.Size, next.SHA256, next.Description = old.Type, old.Size, old.SHA256, old.Description
	next.Text, next.HasText, next.TextNote = old.Text, old.HasText, old.TextNote
	next.Removed, next.Event = false, store.DocRestore
	changed := fmt.Sprintf("brought back version %d (made by %s %s) · %s, %s", version, s.who(old.Author), s.ago(old.CreatedAt),
		typeWords(old.Type), answer.Size(int(old.Size)))
	if cur.Removed {
		changed = "brought back the removed doc · " + changed
	}
	return s.apply(ctx, change{op: "restore", changed: changed, newBytes: old.SHA256 != cur.SHA256}, next, cur.Version)
}
