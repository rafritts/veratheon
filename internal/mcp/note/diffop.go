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
	"github.com/rafritts/veratheon-tyrant/internal/mcp/markdown"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/roster"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// The most of a difference one answer shows.
const (
	DiffMaxLines = 120
	DiffMaxBytes = 8 << 10
)

var diffOp = verb.Op{
	Name:    "diff",
	Summary: "The difference between two versions of a note, as a unified diff computed by Veratheon. Long differences are cut and say so.",
	Args: []verb.Arg{
		{Name: "path", Type: verb.String, Required: true, Summary: "The note."},
		{Name: "from", Type: verb.Integer, Summary: "The older version. Leave it out for the version before to."},
		{Name: "to", Type: verb.Integer, Summary: "The newer version. Leave it out for the current one."},
	},
	Build: buildDiff,
}

func buildDiff(args verb.Args) (verb.Work, error) {
	path, err := args.Need("path")
	if err != nil {
		return verb.Work{}, err
	}
	if path, err = itempath.Clean("path", path); err != nil {
		return verb.Work{}, err
	}
	from, err := args.Int("from", 0)
	if err != nil {
		return verb.Work{}, err
	}
	to, err := args.Int("to", 0)
	if err != nil {
		return verb.Work{}, err
	}
	if from < 0 || to < 0 {
		return verb.Work{}, obs.E(obs.BadRequest, "arguments from and to must be 1 or more", nil)
	}
	return verb.Work{Target: path, Run: func(ctx context.Context, tx *workspace.Tx) (answer.Answer, error) {
		return runDiff(ctx, tx, path, from, to)
	}}, nil
}

func runDiff(ctx context.Context, tx *workspace.Tx, path string, from, to int) (answer.Answer, error) {
	people, err := roster.Load(ctx, tx)
	if err != nil {
		return answer.Answer{}, err
	}
	gate := grantcheck.NewGate(tx)
	if r, err := grantcheck.Allow(ctx, tx, people, grants.Read, grants.Item(path)); err != nil || r != nil {
		return answer.Answer{Refusal: r}, err
	}
	cur, found, err := loadAny(ctx, tx, path)
	if err != nil {
		return answer.Answer{}, err
	}
	if !found {
		return noSuchNote(ctx, tx, gate, path, func(c string) answer.Call { return answer.C("note", "diff", "path", c) })
	}
	if to == 0 {
		to = cur.Version
	}
	if from == 0 {
		from = max(1, to-1)
	}
	for _, v := range []int{from, to} {
		if v > cur.Version {
			return badVersion(cur.Path, v, cur.Version), nil
		}
	}
	if from > to {
		from, to = to, from
	}
	a, err := store.NoteVersion(ctx, tx.Conn, cur.ID, from)
	if err != nil {
		return answer.Answer{}, err
	}
	b, err := store.NoteVersion(ctx, tx.Conn, cur.ID, to)
	if err != nil {
		return answer.Answer{}, err
	}
	var out strings.Builder
	fmt.Fprintf(&out, "difference in %s from version %d (%s, %s) to version %d (%s, %s)",
		cur.Path, from, people.Who(tx, a.Author), answer.Ago(tx.Now, a.CreatedAt), to, people.Who(tx, b.Author), answer.Ago(tx.Now, b.CreatedAt))
	if a.Path != b.Path {
		fmt.Fprintf(&out, "\nmoved from %s to %s", a.Path, b.Path)
	}
	if a.Title != b.Title {
		fmt.Fprintf(&out, "\ntitle: %q → %q", answer.Clip(a.Title, 80), answer.Clip(b.Title, 80))
	}
	lines := unified(markdown.Lines(a.Body), markdown.Lines(b.Body))
	added, removed := lineCounts(a.Body, b.Body)
	switch {
	case len(lines) == 0:
		out.WriteString("\nthe text is the same in both versions")
	default:
		fmt.Fprintf(&out, "\n%s\n--- %s v%d\n+++ %s v%d", countsText(added, removed), a.Path, from, b.Path, to)
		shown, size := 0, 0
		for _, l := range lines {
			l = answer.Clip(l, 200)
			if shown == DiffMaxLines || size+len(l)+1 > DiffMaxBytes {
				break
			}
			out.WriteString("\n" + l)
			shown++
			size += len(l) + 1
		}
		if shown < len(lines) {
			fmt.Fprintf(&out, "\nshowing first %d lines of %d of the difference; narrow it with from and to, or read a version with note op=read path=%s version=%d",
				shown, len(lines), path, to)
		}
	}
	tx.Count(obs.Counts{RowsReturned: 2})

	ans := answer.Answer{Body: out.String()}
	if from > 1 {
		ans.Next = append(ans.Next, answer.C("note", "diff", "path", path, "from", itoa(from-1), "to", itoa(from)))
	}
	ans.Next = append(ans.Next, answer.C("note", "history", "path", path))
	if !cur.Removed && to != cur.Version && tx.May(grants.Write, grants.Item(cur.Path)) {
		ans.Next = append(ans.Next, answer.C("note", "restore", "path", path, "version", itoa(to)))
	}
	pl, err := locate.Path(ctx, tx, people, cur.Path)
	if err != nil {
		return answer.Answer{}, err
	}
	ans.Where = pl.String()
	return ans, nil
}
