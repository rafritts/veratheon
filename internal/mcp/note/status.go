package note

import (
	"context"
	"fmt"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/grants"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/grantcheck"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/itempath"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/locate"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/roster"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

var statusOp = verb.Op{
	Name:    "status",
	Summary: "One line about a note without its text: version, who changed it, when, what the last change did. since=<version> answers: has it changed?",
	Args: []verb.Arg{
		{Name: "path", Type: verb.String, Required: true, Summary: "The note."},
		{Name: "since", Type: verb.Integer, Summary: "The version you last saw. The answer says whether it has changed since, and by whom."},
	},
	Build: buildStatus,
}

func buildStatus(args verb.Args) (verb.Work, error) {
	path, err := args.Need("path")
	if err != nil {
		return verb.Work{}, err
	}
	if path, err = itempath.Clean("path", path); err != nil {
		return verb.Work{}, err
	}
	since, err := args.Int("since", 0)
	if err != nil {
		return verb.Work{}, err
	}
	if since < 0 {
		return verb.Work{}, obs.E(obs.BadRequest, "argument since must be 1 or more", nil)
	}
	return verb.Work{Target: path, Run: func(ctx context.Context, tx *workspace.Tx) (answer.Answer, error) {
		return runStatus(ctx, tx, path, since)
	}}, nil
}

func runStatus(ctx context.Context, tx *workspace.Tx, path string, since int) (answer.Answer, error) {
	people, err := roster.Load(ctx, tx)
	if err != nil {
		return answer.Answer{}, err
	}
	gate := grantcheck.NewGate(tx)
	if r, err := grantcheck.Allow(ctx, tx, people, grants.Read, grants.Item(path)); err != nil || r != nil {
		return answer.Answer{Refusal: r}, err
	}
	info, err := store.NoteInfoByPath(ctx, tx.Conn, path)
	if obs.CodeOf(err) == obs.NotFound {
		return noSuchNote(ctx, tx, gate, path, func(c string) answer.Call { return answer.C("note", "status", "path", c) })
	}
	if err != nil {
		return answer.Answer{}, err
	}
	if since > info.Version {
		return badVersion(path, since, info.Version), nil
	}
	last, err := lastChange(ctx, tx, info)
	if err != nil {
		return answer.Answer{}, err
	}
	body := fmt.Sprintf("note %s · version %d · %s, %s · changed by %s %s: %s",
		path, info.Version, answer.Lines(info.Lines), answer.Size(info.Bytes), people.Who(tx, info.Author), answer.Ago(tx.Now, info.UpdatedAt), last)
	a := answer.Answer{}
	writable := tx.May(grants.Write, grants.Item(path))
	switch {
	case since == 0:
	case since == info.Version:
		body += fmt.Sprintf("\nunchanged since version %d", since)
		if writable {
			a.Next = append(a.Next, answer.C("note", "write", "path", path, "mode", "replace", "based_on", itoa(since), "body", "…"))
		}
	default:
		s, err := sinceText(ctx, tx, people, info.ID, since)
		if err != nil {
			return answer.Answer{}, err
		}
		body += fmt.Sprintf("\nchanged since version %d: yes, %s", since, strings.TrimSuffix(s, ","))
		a.Next = append(a.Next, answer.C("note", "read", "path", path))
	}
	a.Body = body
	tx.Count(obs.Counts{RowsReturned: 1})
	pl, err := locate.Path(ctx, tx, people, path)
	if err != nil {
		return answer.Answer{}, err
	}
	if a.Recent, err = Recent(ctx, tx, people, info.ID, info.Version); err != nil {
		return answer.Answer{}, err
	}
	a.Where = pl.String()
	if since == 0 {
		a.Next = append(a.Next, answer.C("note", "read", "path", path))
	}
	a.Next = append(a.Next, answer.LookAt(itempath.FolderOf(path)))
	return a, nil
}

// lastChange says what the latest version did: "created", or "3 lines
// added, 1 removed".
func lastChange(ctx context.Context, tx *workspace.Tx, info store.NoteInfo) (string, error) {
	if info.Version == 1 {
		return "created it", nil
	}
	prev, err := store.NoteVersion(ctx, tx.Conn, info.ID, info.Version-1)
	if err != nil {
		return "", err
	}
	cur, err := store.NoteVersion(ctx, tx.Conn, info.ID, info.Version)
	if err != nil {
		return "", err
	}
	return countsText(lineCounts(prev.Body, cur.Body)), nil
}
