package doc

import (
	"context"
	"fmt"

	"github.com/rafritts/veratheon-tyrant/internal/grants"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/grantcheck"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/itempath"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/locate"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

var statusOp = verb.Op{
	Name:    "status",
	Summary: "One line about a doc without its text: version, kind, size, who changed it and when. since=<version> answers: has it changed?",
	Args: []verb.Arg{
		pathArg,
		{Name: "since", Type: verb.Integer, Summary: "The version you last saw."},
	},
	Build: func(args verb.Args) (verb.Work, error) {
		path, err := needPath(args)
		if err != nil {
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
	},
}

func runStatus(ctx context.Context, tx *workspace.Tx, path string, since int) (answer.Answer, error) {
	s, err := newSession(ctx, tx, "", retry{})
	if err != nil {
		return answer.Answer{}, err
	}
	if r, err := grantcheck.Allow(ctx, tx, s.people, grants.Read, grants.Item(path)); err != nil || r != nil {
		return answer.Answer{Refusal: r}, err
	}
	d, found, err := load(ctx, tx, path)
	if err != nil {
		return answer.Answer{}, err
	}
	if !found {
		return noSuchDoc(ctx, s, path, func(c string) answer.Call { return answer.C("doc", "status", "path", c) })
	}
	if since > d.Version {
		return badVersion(path, since, d.Version), nil
	}
	last, err := store.DocVersion(ctx, tx.Conn, d.ID, d.Version)
	if err != nil {
		return answer.Answer{}, err
	}
	d.Event = last.Event
	body := fmt.Sprintf("doc %s · version %d · %s, %s · %s by %s %s · text %s", path, d.Version, typeWords(d.Type),
		answer.Size(int(d.Size)), eventWords(d.Event), s.who(d.Author), s.ago(d.UpdatedAt), textShort(d))
	a := answer.Answer{}
	switch {
	case since == 0:
		a.Next = append(a.Next, answer.C("doc", "read", "path", path))
	case since == d.Version:
		body += fmt.Sprintf("\nunchanged since version %d", since)
	default:
		st, err := s.sinceText(ctx, d, since)
		if err != nil {
			return answer.Answer{}, err
		}
		body += fmt.Sprintf("\nchanged since version %d: yes, %s", since, st)
		a.Next = append(a.Next, answer.C("doc", "history", "path", path), answer.C("doc", "read", "path", path))
	}
	a.Body = body
	tx.Count(obs.Counts{RowsReturned: 1})
	pl, err := locate.Path(ctx, tx, s.people, path)
	if err != nil {
		return answer.Answer{}, err
	}
	if a.Recent, err = s.recent(ctx, d); err != nil {
		return answer.Answer{}, err
	}
	a.Where = pl.String()
	a.Next = append(a.Next, answer.LookAt(itempath.FolderOf(path)))
	return a, nil
}

// textShort is the text's state in a few words, for a status line.
func textShort(d store.Doc) string {
	if !d.HasText {
		return "not extracted"
	}
	if p := pageCount(d.Text); p > 0 {
		return "extracted, " + answer.Count(p, "page")
	}
	return "extracted, " + answer.Size(len(d.Text))
}

// eventWords names what made a version, for a bot to read.
func eventWords(event string) string {
	switch event {
	case store.DocCreate:
		return "filed"
	case store.DocRevise:
		return "revised"
	case store.DocDescribe:
		return "described"
	case store.DocRestore:
		return "restored"
	case store.DocRemove:
		return "removed"
	case store.DocUndo:
		return "undo"
	}
	return "changed"
}
