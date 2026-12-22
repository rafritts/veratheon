package doc

import (
	"context"
	"fmt"
	"strings"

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

// historyPage is how many versions one history answer shows.
const historyPage = 20

var historyOp = verb.Op{
	Name: "history",
	Summary: "Every version of a doc, newest first, 20 at a time: time, author, size, content hash, description changes, why. " +
		"Every version stays fetchable.",
	Args: []verb.Arg{
		{Name: "path", Type: verb.String, Required: true, Summary: "The doc, or where a removed doc was."},
		{Name: "from", Type: verb.Integer, Summary: "The newest version to show, to see older ones. Leave it out to start at the current version."},
	},
	Build: func(args verb.Args) (verb.Work, error) {
		path, err := needPath(args)
		if err != nil {
			return verb.Work{}, err
		}
		from, err := args.Int("from", 0)
		if err != nil {
			return verb.Work{}, err
		}
		if from < 0 {
			return verb.Work{}, obs.E(obs.BadRequest, "argument from must be 1 or more", nil)
		}
		return verb.Work{Target: path, Run: func(ctx context.Context, tx *workspace.Tx) (answer.Answer, error) {
			return runHistory(ctx, tx, path, from)
		}}, nil
	},
}

func runHistory(ctx context.Context, tx *workspace.Tx, path string, from int) (answer.Answer, error) {
	s, err := newSession(ctx, tx, "", retry{})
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
		return noSuchDoc(ctx, s, path, func(c string) answer.Call { return answer.C("doc", "history", "path", c) })
	}
	if from == 0 {
		from = cur.Version
	}
	if from > cur.Version {
		return badVersion(path, from, cur.Version), nil
	}
	low := max(1, from-historyPage+1)
	// One version before the page, to tell what its oldest changed.
	vs, err := store.DocVersions(ctx, tx.Conn, cur.ID, max(0, low-2), from-max(0, low-2))
	if err != nil {
		return answer.Answer{}, err
	}
	var b strings.Builder
	state := ""
	if cur.Removed {
		state = " (removed)"
	}
	fmt.Fprintf(&b, "history of %s%s: versions %d–%d of %d, newest first", cur.Path, state, from, low, cur.Version)
	for i := len(vs) - 1; i >= 0 && vs[i].Version >= low; i-- {
		var prev *store.Doc
		if i > 0 {
			prev = &vs[i-1]
		}
		b.WriteString("\n  " + s.versionLine(vs[i], prev))
	}
	if low > 1 {
		fmt.Fprintf(&b, "\n%d older versions not shown", low-1)
	}
	tx.Count(obs.Counts{RowsReturned: int64(from - low + 1)})

	a := answer.Answer{Body: b.String()}
	if low > 1 {
		a.Next = append(a.Next, answer.C("doc", "history", "path", path, "from", itoa(low-1)))
	}
	if cur.Version > 1 {
		a.Next = append(a.Next, answer.C("doc", "fetch", "path", path, "version", itoa(cur.Version-1)))
	}
	if !cur.Removed {
		a.Next = append(a.Next, answer.C("doc", "read", "path", path))
	}
	a.Next = append(a.Next, answer.LookAt(itempath.FolderOf(cur.Path)))
	pl, err := locate.Path(ctx, tx, s.people, cur.Path)
	if err != nil {
		return answer.Answer{}, err
	}
	a.Where = pl.String()
	return a, nil
}

// versionLine is one version: "v3 · 2026-11-26 09:05 UTC (3 minutes ago)
// · sales-bot · revised · PDF, 1.2 MB · sha256 3f2a9c01b7de · why: …".
func (s *session) versionLine(v store.Doc, prev *store.Doc) string {
	line := fmt.Sprintf("v%d · %s (%s) · %s · %s · %s, %s · sha256 %s", v.Version, v.CreatedAt.UTC().Format("2006-01-02 15:04 UTC"),
		s.ago(v.CreatedAt), s.who(v.Author), eventWords(v.Event), typeWords(v.Type), answer.Size(int(v.Size)), shortHash(v.SHA256))
	if prev != nil && prev.SHA256 == v.SHA256 && v.Event != store.DocCreate {
		line += " (same bytes)"
	}
	switch {
	case prev == nil && v.Description != "" && v.Event == store.DocCreate:
		line += " · described"
	case prev != nil && prev.Description != v.Description:
		line += fmt.Sprintf(" · description now %q", answer.Clip(v.Description, 60))
	}
	if v.Why != "" {
		line += fmt.Sprintf(" · why: %q", answer.Clip(v.Why, 120))
	}
	return line
}
