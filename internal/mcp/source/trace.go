package source

import (
	"context"
	"fmt"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/grants"
	"github.com/rafritts/veratheon-tyrant/internal/lineage"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/grantcheck"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/roster"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// Bounds on a trace, so the answer stays about a screen.
const (
	defaultDepth = 3
	maxDepth     = 5
	maxBreadth   = 5  // links shown under one thing
	maxTreeLines = 24 // lines in each direction
)

var traceOp = verb.Op{
	Name:    "trace",
	Summary: "Where an item came from and what was made from it, as a small tree both ways. Works on a pointer too.",
	Args: []verb.Arg{
		{Name: "item", Type: verb.String, Required: true, Summary: "A note path, table, #reference or pointer name."},
		{Name: "depth", Type: verb.Integer, Summary: "Steps each way, 1 to 5 (3)."},
	},
	Build: buildTrace,
}

func buildTrace(args verb.Args) (verb.Work, error) {
	name, err := args.Need("item")
	if err != nil {
		return verb.Work{}, err
	}
	depth, err := args.Int("depth", defaultDepth)
	if err != nil {
		return verb.Work{}, err
	}
	if depth < 1 || depth > maxDepth {
		return verb.Work{}, obs.Ef(obs.BadRequest, nil, "argument depth must be 1 to %d", maxDepth)
	}
	name = strings.TrimSpace(name)
	return verb.Work{Target: name, Run: func(ctx context.Context, tx *workspace.Tx) (answer.Answer, error) {
		return runTrace(ctx, tx, name, depth)
	}}, nil
}

func runTrace(ctx context.Context, tx *workspace.Tx, name string, depth int) (answer.Answer, error) {
	people, err := roster.Load(ctx, tx)
	if err != nil {
		return answer.Answer{}, err
	}
	gate := grantcheck.NewGate(tx)
	it, refused, err := findItem(ctx, tx, gate, name, true, func(c string) answer.Call {
		return answer.C("source", "trace", "item", c)
	})
	if err != nil || refused != nil {
		return deref(refused), err
	}
	readOn := it.target()
	if it.thing.Kind == "pointer" {
		a, err := store.AreaByName(ctx, tx.Conn, it.pointer.Area)
		if err != nil {
			return answer.Answer{}, err
		}
		readOn = grants.Folder(a.Folder)
	}
	if r, err := grantcheck.Allow(ctx, tx, people, grants.Read, readOn); err != nil || r != nil {
		return answer.Answer{Refusal: r}, err
	}

	w := &walker{ctx: ctx, tx: tx, can: visible(ctx, tx, gate), depth: depth}
	head, err := lineage.Show(ctx, tx.Conn, it.thing, nil)
	if err != nil {
		return answer.Answer{}, err
	}
	var b strings.Builder
	fmt.Fprintf(&b, "trace: %s\n", head.Line())
	var next []answer.Call
	for _, dir := range []struct {
		title string
		up    bool
	}{{"made from", true}, {"used by", false}} {
		if it.thing.Kind == "pointer" && dir.up {
			continue
		}
		w.lines, w.cut, w.next, w.seen = nil, 0, nil, map[lineage.Thing]bool{it.thing: true}
		total, err := w.walk(it.thing, dir.up, 1)
		if err != nil {
			return answer.Answer{}, err
		}
		switch {
		case total == 0 && dir.up:
			fmt.Fprintf(&b, "  %s: nothing declared; source op=declare item=%s sources=… says what it was made from\n", dir.title, it.name)
		case total == 0:
			fmt.Fprintf(&b, "  %s: nothing declares it as a source\n", dir.title)
		default:
			fmt.Fprintf(&b, "  %s (%s):\n", dir.title, answer.Count(total, "link"))
			b.WriteString(strings.Join(w.lines, "\n") + "\n")
			if w.cut > 0 {
				fmt.Fprintf(&b, "    … %d more not shown (depth %d, at most %d per step)\n", w.cut, depth, maxBreadth)
			}
		}
		next = append(next, w.next...)
	}
	tx.Count(obs.Counts{RowsReturned: 1})
	at, err := where(ctx, tx, people, it)
	if err != nil {
		return answer.Answer{}, err
	}
	a := answer.Answer{Body: strings.TrimRight(b.String(), "\n"), Where: at}
	if it.thing.Kind != "pointer" && tx.May(grants.Write, it.target()) {
		a.Next = append(a.Next, answer.C("source", "declare", "item", it.name, "sources", "…"))
	}
	a.Next = append(a.Next, next...)
	if it.thing.Kind == "note" || it.thing.Kind == "doc" {
		a.Next = append(a.Next, answer.LookAt(it.name))
	}
	return a, nil
}

// walker draws one direction of a trace as an indented tree, visiting each
// thing once and stopping at the depth and breadth bounds, counting what
// it left out.
type walker struct {
	ctx   context.Context
	tx    *workspace.Tx
	can   lineage.Visible
	depth int
	lines []string
	cut   int
	seen  map[lineage.Thing]bool
	next  []answer.Call
}

// walk draws the links from (up) or to (down) th at level and returns how
// many links th has in that direction.
func (w *walker) walk(th lineage.Thing, up bool, level int) (int, error) {
	if th.Kind == "text" || (up && th.Kind == "pointer") {
		return 0, nil
	}
	kind, key := th.Kind, th.Key
	var links []store.Link
	var total int
	var err error
	if up {
		links, total, err = store.LinksFrom(w.ctx, w.tx.Conn, kind, key, maxBreadth)
	} else {
		links, total, err = store.LinksTo(w.ctx, w.tx.Conn, kind, key, maxBreadth)
	}
	if err != nil {
		return 0, err
	}
	for _, l := range links {
		other := lineage.Thing{Kind: l.ToKind, Key: l.ToKey}
		if !up {
			other = lineage.Thing{Kind: l.FromKind, Key: l.FromKey}
		}
		if len(w.lines) >= maxTreeLines {
			w.cut++
			continue
		}
		sh, err := lineage.Show(w.ctx, w.tx.Conn, other, w.can)
		if err != nil {
			return 0, err
		}
		line := strings.Repeat("  ", level+1) + sh.Line()
		if w.seen[other] {
			w.lines = append(w.lines, line+" (shown above)")
			continue
		}
		w.seen[other] = true
		w.lines = append(w.lines, line)
		if sh.Hidden || sh.Removed {
			continue
		}
		if level == 1 && len(w.next) < 2 && (other.Kind == "note" || other.Kind == "doc" || other.Kind == "table") {
			w.next = append(w.next, answer.C("source", "trace", "item", sh.Name))
		}
		if level < w.depth {
			if _, err := w.walk(other, up, level+1); err != nil {
				return 0, err
			}
		} else if n, err := w.count(other, up); err != nil {
			return 0, err
		} else {
			w.cut += n
		}
	}
	w.cut += total - len(links)
	return total, nil
}

// count is how many links lie beyond the depth bound under th.
func (w *walker) count(th lineage.Thing, up bool) (int, error) {
	if th.Kind == "text" || th.Kind == "pointer" && up {
		return 0, nil
	}
	if up {
		return store.CountLinksFrom(w.ctx, w.tx.Conn, th.Kind, th.Key)
	}
	_, n, err := store.LinksTo(w.ctx, w.tx.Conn, th.Kind, th.Key, 0)
	return n, err
}
