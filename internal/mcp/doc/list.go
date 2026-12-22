package doc

import (
	"context"
	"fmt"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/grantcheck"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/itempath"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/locate"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// listPage is how many docs one list answer shows.
const listPage = 20

var listOp = verb.Op{
	Name:    "list",
	Summary: "The docs under a folder, by path, 20 at a time, each with kind, size, version and description.",
	Args: []verb.Arg{
		{Name: "folder", Type: verb.String, Summary: "Left out: your home folder; / for all."},
		{Name: "from", Type: verb.Integer, Summary: "Where the page starts."},
	},
	Build: func(args verb.Args) (verb.Work, error) {
		folder, err := args.String("folder")
		if err != nil {
			return verb.Work{}, err
		}
		sent := strings.TrimSpace(folder) != ""
		if folder, err = itempath.CleanFolder("folder", folder); err != nil {
			return verb.Work{}, err
		}
		from, err := args.Int("from", 0)
		if err != nil {
			return verb.Work{}, err
		}
		if from < 0 {
			return verb.Work{}, obs.E(obs.BadRequest, "argument from must be 0 or more", nil)
		}
		return verb.Work{Target: folder, Run: func(ctx context.Context, tx *workspace.Tx) (answer.Answer, error) {
			f := folder
			if !sent {
				f = tx.Caller.HomeFolder()
			}
			return runList(ctx, tx, f, from)
		}}, nil
	},
}

func runList(ctx context.Context, tx *workspace.Tx, folder string, from int) (answer.Answer, error) {
	s, err := newSession(ctx, tx, "", retry{})
	if err != nil {
		return answer.Answer{}, err
	}
	all, err := store.DocsUnder(ctx, tx.Conn, folder)
	if err != nil {
		return answer.Answer{}, err
	}
	var seen []store.Doc
	hidden := 0
	for _, d := range all {
		ok, err := s.gate.Readable(d.Path)
		if err != nil {
			return answer.Answer{}, err
		}
		if ok {
			seen = append(seen, d)
		} else {
			hidden++
		}
	}
	name := folder
	if name == "" {
		name = "the whole workspace"
	}
	var b strings.Builder
	switch {
	case len(seen) == 0:
		fmt.Fprintf(&b, "no docs you can read under %s", name)
	case from >= len(seen):
		fmt.Fprintf(&b, "docs under %s: %d in all; from=%d is past the end", name, len(seen), from)
	default:
		page := seen[from:min(len(seen), from+listPage)]
		fmt.Fprintf(&b, "docs under %s: showing %d–%d of %d", name, from+1, from+len(page), len(seen))
		for _, d := range page {
			desc := ""
			if d.Description != "" {
				desc = fmt.Sprintf("  %q", answer.Clip(d.Description, 60))
			}
			fmt.Fprintf(&b, "\n  %s%s · %s, %s · v%d · text %s · changed by %s %s", d.Path, desc, typeWords(d.Type),
				answer.Size(int(d.Size)), d.Version, textWord(d), s.who(d.Author), s.ago(d.UpdatedAt))
		}
	}
	closed, ask, _ := grantcheck.Closed(ctx, tx, folder, len(seen), hidden, "")
	switch {
	case ask != nil:
		fmt.Fprintf(&b, "\n%s", closed)
	case hidden > 0:
		fmt.Fprintf(&b, "\n%d more you hold no Grant to read", hidden)
	}
	tx.Count(obs.Counts{RowsReturned: int64(min(listPage, max(0, len(seen)-from)))})

	a := answer.Answer{Body: b.String()}
	if ask != nil {
		a.Next = append(a.Next, *ask)
	}
	if from+listPage < len(seen) {
		a.Next = append(a.Next, answer.C("doc", "list", "folder", folderArg(folder), "from", itoa(from+listPage)))
	}
	if from < len(seen) {
		a.Next = append(a.Next, answer.C("doc", "read", "path", seen[from].Path))
	}
	a.Next = append(a.Next, answer.LookAt(folder))
	if folder != "" {
		pl, err := locate.Path(ctx, tx, s.people, folder)
		if err != nil {
			return answer.Answer{}, err
		}
		a.Where = pl.String()
	}
	return a, nil
}

// textWord is "yes" or "no" for whether a listed doc has text; a
// listing does not load the text itself.
func textWord(d store.Doc) string {
	if d.HasText {
		return "yes"
	}
	return "no"
}

// folderArg is a folder as a call writes it; "/" names the whole
// workspace, since an empty folder argument means the home folder.
func folderArg(f string) string {
	if f == "" {
		return "/"
	}
	return f
}
