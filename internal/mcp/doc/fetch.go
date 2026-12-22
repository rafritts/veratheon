package doc

import (
	"context"
	"fmt"
	"path"

	"github.com/rafritts/veratheon-tyrant/internal/blobs"
	"github.com/rafritts/veratheon-tyrant/internal/grants"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/grantcheck"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/locate"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

func fetchOp(d *deps) verb.Op {
	return verb.Op{
		Name:    "fetch",
		Summary: "A short-lived address for a doc's bytes, current or any past version, to download with a plain GET.",
		Args: []verb.Arg{
			pathArg,
			{Name: "version", Type: verb.Integer, Summary: "A past version. Leave it out for the current one."},
		},
		Build: func(args verb.Args) (verb.Work, error) {
			p, err := needPath(args)
			if err != nil {
				return verb.Work{}, err
			}
			version, err := args.Int("version", 0)
			if err != nil {
				return verb.Work{}, err
			}
			if version < 0 {
				return verb.Work{}, obs.E(obs.BadRequest, "argument version must be 1 or more", nil)
			}
			return verb.Work{Target: p, Run: func(ctx context.Context, tx *workspace.Tx) (answer.Answer, error) {
				return runFetch(ctx, tx, d, p, version)
			}}, nil
		},
	}
}

func runFetch(ctx context.Context, tx *workspace.Tx, d *deps, p string, version int) (answer.Answer, error) {
	s, err := newSession(ctx, tx, "", retry{})
	if err != nil {
		return answer.Answer{}, err
	}
	if r, err := grantcheck.Allow(ctx, tx, s.people, grants.Read, grants.Item(p)); err != nil || r != nil {
		return answer.Answer{Refusal: r}, err
	}
	cur, found, err := load(ctx, tx, p)
	if err != nil {
		return answer.Answer{}, err
	}
	if !found {
		return noSuchDoc(ctx, s, p, func(c string) answer.Call { return answer.C("doc", "fetch", "path", c) })
	}
	doc := cur
	if version > 0 && version != cur.Version {
		if version > cur.Version {
			return badVersion(p, version, cur.Version), nil
		}
		if doc, err = store.DocVersion(ctx, tx.Conn, cur.ID, version); err != nil {
			return answer.Answer{}, err
		}
	}
	name := path.Base(doc.Path)
	url, exp, err := d.blobs.SignGet(ctx, blobs.Key(tx.WorkspaceID, doc.SHA256), fetchLasts, name)
	if err != nil {
		return answer.Answer{}, err
	}
	tx.Count(obs.Counts{RowsReturned: 1})
	body := fmt.Sprintf("download address for %s, version %d: %s, %s (%d bytes), sha256 %s, valid until %s\n\n  GET %s\n\n  curl -sS -o %s '%s'",
		doc.Path, doc.Version, typeWords(doc.Type), answer.Size(int(doc.Size)), doc.Size, doc.SHA256,
		exp.UTC().Format("2006-01-02 15:04 UTC"), url, name, url)
	if doc.HasText {
		body += "\n\nThe text is already extracted: doc op=read gives it without downloading."
	}
	pl, err := locate.Path(ctx, tx, s.people, doc.Path)
	if err != nil {
		return answer.Answer{}, err
	}
	a := answer.Answer{Body: body, Where: pl.String()}
	if doc.HasText {
		a.Next = append(a.Next, answer.C("doc", "read", "path", doc.Path))
	}
	a.Next = append(a.Next, answer.C("doc", "history", "path", doc.Path))
	return a, nil
}
