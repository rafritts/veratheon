package watch

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/roster"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// treeLines is the most folder lines one tree shows; treeChildren the most
// subfolders shown under one folder below the top level.
const (
	treeLines    = 30
	treeChildren = 6
)

var treeOp = verb.Op{
	Name:    "tree",
	Summary: "The map: areas and folders with counts, sizes, last change and custodian. at=<folder/> to start lower, depth= (default 2) to see deeper.",
	Args:    []verb.Arg{argAt, {Name: "depth", Type: verb.Integer, Summary: "Folder levels, 1–6."}},
	Rank:    rank,
	Build: func(args verb.Args) (verb.Work, error) {
		at, err := args.String("at")
		if err != nil {
			return verb.Work{}, err
		}
		at = strings.TrimPrefix(strings.TrimSpace(at), "/")
		if at != "" && !strings.HasSuffix(at, "/") {
			at += "/"
		}
		depth, err := args.Int("depth", 2)
		if err != nil {
			return verb.Work{}, err
		}
		if depth < 1 || depth > 6 {
			return verb.Work{}, obs.E(obs.BadRequest, "argument depth must be between 1 and 6", nil)
		}
		return verb.Work{Target: orRoot(at), Run: func(ctx context.Context, tx *workspace.Tx) (answer.Answer, error) {
			return tree(ctx, tx, at, depth)
		}}, nil
	},
}

func orRoot(at string) string {
	if at == "" {
		return "/"
	}
	return at
}

// node is one folder with everything under it rolled up.
type node struct {
	path      string
	notes     int64
	bytes     int64
	last      time.Time
	lastBy    string
	children  map[string]*node
	area      string
	custodian string // who answers, set when the folder has its own custody row
}

func newNode(path string) *node { return &node{path: path, children: map[string]*node{}} }

func tree(ctx context.Context, tx *workspace.Tx, at string, depth int) (answer.Answer, error) {
	people, err := roster.Load(ctx, tx)
	if err != nil {
		return answer.Answer{}, err
	}
	root := newNode(at)
	var c cond
	c.add("removed = 0")
	c.prefix("path", at)
	rows, err := tx.Conn.QueryContext(ctx, `SELECT path, length(CAST(body AS BLOB)), updated_at, author FROM v_notes`+c.where(), c.args...)
	if err != nil {
		return answer.Answer{}, obs.E(obs.Internal, "list notes for the tree", err)
	}
	for rows.Next() {
		var path, at2, author string
		var n int64
		if err := rows.Scan(&path, &n, &at2, &author); err != nil {
			rows.Close()
			return answer.Answer{}, obs.E(obs.Internal, "read note for the tree", err)
		}
		t, _ := store.ParseTime(at2)
		root.add(strings.TrimPrefix(path, at), n, t, author)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return answer.Answer{}, obs.E(obs.Internal, "list notes for the tree", err)
	}
	if err := markFolders(ctx, tx, people, root, at); err != nil {
		return answer.Answer{}, err
	}
	folders := root.count() - 1
	var b strings.Builder
	title := "the workspace"
	if at != "" {
		title = at
	}
	fmt.Fprintf(&b, "watch op=tree: %s · %s, %s in %s · depth %d", title, count(root.notes, "note"), size(root.bytes), count(int64(folders), "folder"), depth)
	if !root.last.IsZero() {
		fmt.Fprintf(&b, " · last change %s by %s", ago(tx.Now, root.last), people.Name(root.lastBy))
	}
	lines, hidden := 0, 0
	var biggest *node
	var walk func(n *node, level int)
	walk = func(n *node, level int) {
		kids := n.sorted()
		for i, ch := range kids {
			if level > 1 && i == treeChildren && lines < treeLines {
				lines++
				fmt.Fprintf(&b, "\n%s… %s more: watch op=tree at=%s", strings.Repeat("  ", level), count(int64(len(kids)-i), "folder"), n.path)
				break
			}
			if lines == treeLines {
				hidden += ch.count()
				continue
			}
			lines++
			b.WriteString("\n" + strings.Repeat("  ", level) + ch.line(tx.Now, people))
			if level == 1 && (biggest == nil || ch.notes > biggest.notes) {
				biggest = ch
			}
			if level < depth {
				walk(ch, level+1)
			} else if k := ch.count() - 1; k > 0 {
				fmt.Fprintf(&b, " · %s below", count(int64(k), "folder"))
			}
		}
	}
	walk(root, 1)
	if hidden > 0 {
		fmt.Fprintf(&b, "\n  … %s more not shown: start lower with at=", count(int64(hidden), "folder"))
	}
	tx.Count(obs.Counts{RowsReturned: int64(lines)})
	var next []answer.Call
	if biggest != nil {
		next = append(next, answer.C("watch", "tree", "at", biggest.path), answer.C("watch", "item", "at", biggest.path))
	}
	if at != "" {
		next = append(next, answer.C("look", "", "at", at))
	}
	next = append(next, answer.C("watch", "structure"))
	return answer.Answer{Body: b.String(), Next: next}, nil
}

// add rolls a note at rel (relative to n) into n and every folder on the
// way down.
func (n *node) add(rel string, bytes int64, at time.Time, author string) {
	n.notes++
	n.bytes += bytes
	if at.After(n.last) {
		n.last, n.lastBy = at, author
	}
	seg, rest, isFolder := strings.Cut(rel, "/")
	if !isFolder {
		return
	}
	ch := n.child(seg)
	ch.add(rest, bytes, at, author)
}

func (n *node) child(seg string) *node {
	ch, ok := n.children[seg]
	if !ok {
		ch = newNode(n.path + seg + "/")
		n.children[seg] = ch
	}
	return ch
}

// ensure makes the folder rel (relative to n, ending in "/") exist.
func (n *node) ensure(rel string) *node {
	cur := n
	for _, seg := range strings.Split(strings.TrimSuffix(rel, "/"), "/") {
		if seg != "" {
			cur = cur.child(seg)
		}
	}
	return cur
}

func (n *node) count() int {
	k := 1
	for _, ch := range n.children {
		k += ch.count()
	}
	return k
}

func (n *node) sorted() []*node {
	out := make([]*node, 0, len(n.children))
	for _, ch := range n.children {
		out = append(out, ch)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].path < out[j].path })
	return out
}

func (n *node) line(now time.Time, people *roster.People) string {
	s := n.path
	if n.area != "" {
		s += "  area " + n.area
	}
	s += " · " + count(n.notes, "note") + ", " + size(n.bytes)
	if !n.last.IsZero() {
		s += " · changed " + ago(now, n.last) + " by " + people.Name(n.lastBy)
	}
	if n.custodian != "" {
		s += " · custodian " + n.custodian
	}
	return s
}

// markFolders adds the areas' folders and the folders with custody rows,
// so empty ones show, and labels them.
func markFolders(ctx context.Context, tx *workspace.Tx, people *roster.People, root *node, at string) error {
	areas, err := store.Areas(ctx, tx.Conn)
	if err != nil {
		return err
	}
	for _, a := range areas {
		if a.Archived || !strings.HasPrefix(a.Folder, at) || a.Folder == at {
			continue
		}
		root.ensure(strings.TrimPrefix(a.Folder, at)).area = a.Name
	}
	custody, err := store.AllCustody(ctx, tx.Conn)
	if err != nil {
		return err
	}
	for _, c := range custody {
		if c.Kind != "folder" || !strings.HasPrefix(c.Target, at) || c.Target == at {
			continue
		}
		root.ensure(strings.TrimPrefix(c.Target, at)).custodian = people.Custodian(tx, c.Custodian)
	}
	return nil
}
