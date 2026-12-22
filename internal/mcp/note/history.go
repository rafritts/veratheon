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

// HistoryPage is how many versions one history answer shows.
const HistoryPage = 20

var historyOp = verb.Op{
	Name:    "history",
	Summary: "Every version of a note, newest first, 20 at a time: number, time, author, lines added and removed, why, and moves, removals and restores.",
	Args: []verb.Arg{
		{Name: "path", Type: verb.String, Required: true, Summary: "The note, or where a removed note was."},
		{Name: "from", Type: verb.Integer, Summary: "The newest version to show, to see older ones. Leave it out to start at the current version."},
	},
	Build: buildHistory,
}

func buildHistory(args verb.Args) (verb.Work, error) {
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
	if from < 0 {
		return verb.Work{}, obs.E(obs.BadRequest, "argument from must be 1 or more", nil)
	}
	return verb.Work{Target: path, Run: func(ctx context.Context, tx *workspace.Tx) (answer.Answer, error) {
		return runHistory(ctx, tx, path, from)
	}}, nil
}

func runHistory(ctx context.Context, tx *workspace.Tx, path string, from int) (answer.Answer, error) {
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
		return noSuchNote(ctx, tx, gate, path, func(c string) answer.Call { return answer.C("note", "history", "path", c) })
	}
	if from == 0 {
		from = cur.Version
	}
	if from > cur.Version {
		return badVersion(path, from, cur.Version), nil
	}
	low := max(1, from-HistoryPage+1)
	// One version before the page, to count the lines its oldest changed.
	vs, err := store.NoteVersions(ctx, tx.Conn, cur.ID, max(0, low-2), from-max(0, low-2))
	if err != nil {
		return answer.Answer{}, err
	}
	bodies := map[int]string{}
	for v := max(1, low-1); v <= from; v++ {
		n, err := store.NoteVersion(ctx, tx.Conn, cur.ID, v)
		if err != nil {
			return answer.Answer{}, err
		}
		bodies[v] = n.Body
	}
	var b strings.Builder
	state := ""
	if cur.Removed {
		state = " (removed)"
	}
	fmt.Fprintf(&b, "history of %s%s: versions %d–%d of %d, newest first", cur.Path, state, from, low, cur.Version)
	for i := len(vs) - 1; i >= 0; i-- {
		v := vs[i]
		if v.Version < low {
			break
		}
		prevPath := ""
		if i > 0 {
			prevPath = vs[i-1].Path
		}
		b.WriteString("\n  " + versionLine(tx, people, v, prevPath, bodies))
	}
	if low > 1 {
		fmt.Fprintf(&b, "\n%d older versions not shown", low-1)
	}
	tx.Count(obs.Counts{RowsReturned: int64(from - low + 1)})

	a := answer.Answer{Body: b.String()}
	if low > 1 {
		a.Next = append(a.Next, answer.C("note", "history", "path", path, "from", itoa(low-1)))
	}
	if cur.Version > 1 && !cur.Removed {
		a.Next = append(a.Next, answer.C("note", "diff", "path", path, "from", itoa(cur.Version-1), "to", itoa(cur.Version)))
	}
	if !cur.Removed {
		a.Next = append(a.Next, answer.C("note", "read", "path", path))
	}
	a.Next = append(a.Next, answer.LookAt(itempath.FolderOf(cur.Path)))
	pl, err := locate.Path(ctx, tx, people, cur.Path)
	if err != nil {
		return answer.Answer{}, err
	}
	a.Where = pl.String()
	return a, nil
}

// versionLine is one version: "v4 · 2026-11-26 09:05 UTC (3 minutes ago)
// · sales-bot · edited · 2 lines added, 1 removed · why: \"fix the total\"".
func versionLine(tx *workspace.Tx, people *roster.People, v store.VersionInfo, prevPath string, bodies map[int]string) string {
	what := eventWords(v.Event)
	switch {
	case v.Event == store.EventMove:
		what = "moved from " + prevPath + " to " + v.Path
	case prevPath != "" && prevPath != v.Path:
		what += ", moved from " + prevPath + " to " + v.Path
	case v.Event == store.EventCreate:
		what = "created, " + answer.Lines(v.Lines)
	}
	s := fmt.Sprintf("v%d · %s (%s) · %s · %s", v.Version, v.CreatedAt.UTC().Format("2006-01-02 15:04 UTC"),
		answer.Ago(tx.Now, v.CreatedAt), people.Who(tx, v.Author), what)
	if v.Version > 1 && v.Event != store.EventCreate && v.Event != store.EventMove && v.Event != store.EventRemove {
		if prev, ok := bodies[v.Version-1]; ok {
			s += " · " + countsText(lineCounts(prev, bodies[v.Version]))
		}
	}
	if v.Why != "" {
		s += " · why: " + fmt.Sprintf("%q", answer.Clip(v.Why, 120))
	}
	return s
}
