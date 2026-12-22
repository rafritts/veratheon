package issue

import (
	"context"
	"sort"
	"strconv"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/grants"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/refs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// A bot opened an issue on rows five active issues already
// cited, under a title none of them shared, and the title check said none.
// So the check at open also offers active issues that have cited what the
// new one cites: rows, tables, notes, docs, issues, queues and items. It
// names only issues and references the caller may read, with the same
// Grant checks a read of an issue's references makes.

// citesShown is the most shared references one line names.
const citesShown = 4

// Citing is an active issue that has cited what a new issue cites.
type Citing struct {
	Issue store.Issue
	Refs  []string // the shared references, as the new issue writes them
	table []string // for each of Refs, its table when it is a row
	// narrow: it shares a row, note or other single thing, not only whole
	// tables.
	narrow bool
}

// SharedCitations is the active issues, outside skip, that have cited a
// row, note or other single thing found names: the dupShown sharing most.
// An issue that shares only whole tables is left out.
func SharedCitations(ctx context.Context, tx *workspace.Tx, found []refs.Target, skip map[int64]bool) ([]Citing, error) {
	if !tx.May(grants.Read, grants.Folder(store.FolderIssue)) {
		return nil, nil
	}
	byIssue := map[int64]*Citing{}
	var order []int64
	for _, t := range found {
		kind, key := refKey(t)
		if kind == "" || kind == "principal" || kind == "group" || !readableTarget(tx, t) {
			continue
		}
		rs, err := store.WorkRefsTo(ctx, tx.Conn, kind, key)
		if err != nil {
			return nil, err
		}
		written := t.Ref.String()
		for _, r := range rs {
			if r.FromKind != "issue" || skip[r.FromID] {
				continue
			}
			c := byIssue[r.FromID]
			if c == nil {
				c = &Citing{}
				byIssue[r.FromID] = c
				order = append(order, r.FromID)
			}
			if n := len(c.Refs); n == 0 || c.Refs[n-1] != written {
				c.Refs = append(c.Refs, written)
				c.table = append(c.table, rowTable(t))
			}
			c.narrow = c.narrow || t.What != refs.Table
		}
	}
	var out []Citing
	for _, id := range order {
		i, err := store.IssueByID(ctx, tx.Conn, id)
		if obs.CodeOf(err) == obs.NotFound {
			continue // gone from the workspace
		}
		if err != nil {
			return nil, err
		}
		if i.Status != store.IssueOpen && i.Status != store.IssueInProgress && i.Status != store.IssueBlocked {
			continue
		}
		c := byIssue[id]
		if !c.narrow {
			// Four issues about four different rows were
			// each refused as a repeat of the first, because every body
			// named the table. Sharing only a table is not a likeness.
			continue
		}
		c.Issue = i
		out = append(out, *c)
	}
	sort.SliceStable(out, func(a, b int) bool { return len(out[a].Refs) > len(out[b].Refs) })
	if len(out) > dupShown {
		out = out[:dupShown]
	}
	return out, nil
}

// readableTarget says whether the caller may read what t names, as an
// issue's references are shown (nowNamed).
func readableTarget(tx *workspace.Tx, t refs.Target) bool {
	switch t.What {
	case refs.Note:
		return tx.May(grants.Read, grants.Item(t.Note.Path))
	case refs.Doc:
		return tx.May(grants.Read, grants.Item(t.Doc.Path))
	case refs.Table, refs.Row:
		return tx.May(grants.Read, grants.Table(t.Table))
	case refs.Issue:
		return true // the issues folder was checked by the caller
	case refs.Queue:
		return tx.May(grants.Read, grants.Folder(t.Queue.Folder()))
	case refs.Item:
		return tx.May(grants.Read, grants.Folder(store.FolderQueue+t.Item.Queue+"/"))
	}
	return false
}

func rowTable(t refs.Target) string {
	if t.What == refs.Row {
		return t.Table
	}
	return ""
}

// cited is a Citing's shared references for one line: a row after one of
// the same table is written as /id, and past citesShown the rest are
// counted.
func cited(c Citing) string {
	var parts []string
	for k, r := range c.Refs {
		if k == citesShown {
			parts = append(parts, "and "+strconv.Itoa(len(c.Refs)-k)+" more")
			break
		}
		if k > 0 && c.table[k] != "" && c.table[k] == c.table[k-1] {
			r = "/" + strings.TrimPrefix(r, "#"+c.table[k]+"/")
		}
		parts = append(parts, r)
	}
	return strings.Join(parts, ", ")
}
