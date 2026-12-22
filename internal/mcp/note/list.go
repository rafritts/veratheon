package note

import (
	"context"
	"fmt"
	"strings"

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

// ListPage is how many notes one list answer shows.
const ListPage = 20

var listOp = verb.Op{
	Name:    "list",
	Summary: "The notes under a folder, by path, 20 at a time, each with title, version and last change.",
	Args: []verb.Arg{
		{Name: "folder", Type: verb.String, Summary: "Such as finance/reports/. Leave it out for your home folder."},
		{Name: "from", Type: verb.Integer, Summary: "How many to skip, to see the next page."},
	},
	Build: buildList,
}

func buildList(args verb.Args) (verb.Work, error) {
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
}

func runList(ctx context.Context, tx *workspace.Tx, folder string, from int) (answer.Answer, error) {
	people, err := roster.Load(ctx, tx)
	if err != nil {
		return answer.Answer{}, err
	}
	gate := grantcheck.NewGate(tx)
	all, err := store.NoteInfosUnder(ctx, tx.Conn, folder)
	if err != nil {
		return answer.Answer{}, err
	}
	var seen []store.NoteInfo
	hidden := 0
	for _, n := range all {
		ok, err := gate.Readable(n.Path)
		if err != nil {
			return answer.Answer{}, err
		}
		if ok {
			seen = append(seen, n)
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
		fmt.Fprintf(&b, "no notes you can read under %s", name)
	case from >= len(seen):
		fmt.Fprintf(&b, "notes under %s: %d in all; from=%d is past the end", name, len(seen), from)
	default:
		page := seen[from:min(len(seen), from+ListPage)]
		fmt.Fprintf(&b, "notes under %s: showing %d–%d of %d", name, from+1, from+len(page), len(seen))
		for _, n := range page {
			title := ""
			if n.Title != "" {
				title = "  " + fmt.Sprintf("%q", answer.Clip(n.Title, 60))
			}
			fmt.Fprintf(&b, "\n  %s%s · v%d · %s · changed by %s %s",
				n.Path, title, n.Version, answer.Lines(n.Lines), people.Who(tx, n.Author), answer.Ago(tx.Now, n.UpdatedAt))
		}
	}
	closed, ask, _ := grantcheck.Closed(ctx, tx, folder, len(seen), hidden, "")
	switch {
	case ask != nil:
		fmt.Fprintf(&b, "\n%s", closed)
	case hidden > 0:
		fmt.Fprintf(&b, "\n%d more you hold no Grant to read", hidden)
	}
	tx.Count(obs.Counts{RowsReturned: int64(min(ListPage, max(0, len(seen)-from)))})

	a := answer.Answer{Body: b.String()}
	if ask != nil {
		a.Next = append(a.Next, *ask)
	}
	if from+ListPage < len(seen) {
		a.Next = append(a.Next, answer.C("note", "list", "folder", folderArg(folder), "from", itoa(from+ListPage)))
	}
	if from < len(seen) {
		a.Next = append(a.Next, answer.C("note", "read", "path", seen[from].Path))
	}
	a.Next = append(a.Next, answer.LookAt(folder))
	if folder != "" {
		pl, err := locate.Path(ctx, tx, people, folder)
		if err != nil {
			return answer.Answer{}, err
		}
		a.Where = pl.String()
	}
	return a, nil
}

// folderArg is a folder as a call writes it; "/" names the whole workspace,
// since an empty folder argument means the home folder.
func folderArg(f string) string {
	if f == "" {
		return "/"
	}
	return f
}
