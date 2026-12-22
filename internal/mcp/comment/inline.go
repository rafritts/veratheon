package comment

import (
	"context"
	"fmt"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/grants"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/grantcheck"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/markdown"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/roster"
	"github.com/rafritts/veratheon-tyrant/internal/refs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// Budgets for what a thread shows inline: the docs' "up to 40 quoted
// lines", shared by the anchor and every reference, and at most ten
// references. Past a budget the answer says so and gives the call.
const (
	maxQuotedLines = 40
	maxInlineRefs  = 10
	maxLineRunes   = 160
)

// RefView is one reference in a thread, resolved now: what it is, its data
// already shown within the budget, and the exact call that fetches it.
type RefView struct {
	Ref  string // as written: "#general/plan L2-3"
	What string // note, doc, lines, version, change, table, row, principal, group, missing
	Is   string // in a few words
	// Version is the version quoted lines were read from, 0 for others.
	Version int
	Data    []string // lines, or a row's columns, or nothing
	// Cut says the data was held to the budget and how much was left out.
	Cut string
	// Call fetches it, or asks for the Grant to read it. Nil when it
	// names nothing.
	Call *answer.Call
}

// budget is what is left to show inline in one answer.
type budget struct{ lines int }

func (b *budget) take(lines []string) ([]string, int) {
	n := min(len(lines), b.lines)
	b.lines -= n
	return lines[:n], len(lines) - n
}

// threadRefs collects the distinct references in a thread's comments, in
// the order they were first written.
func threadRefs(cs []store.Comment) (out []string, more int) {
	seen := map[string]bool{}
	for _, c := range cs {
		for _, r := range c.Refs {
			if seen[r] {
				continue
			}
			seen[r] = true
			if len(out) == maxInlineRefs {
				more++
				continue
			}
			out = append(out, r)
		}
	}
	return out, more
}

// resolveRefs resolves each reference for the caller, fresh.
func resolveRefs(ctx context.Context, tx *workspace.Tx, people *roster.People, gate *grantcheck.Gate, written []string, b *budget) ([]RefView, error) {
	rs := &refs.Resolver{Conn: tx.Conn, Readable: gate.Readable}
	var out []RefView
	for _, w := range written {
		r, ok := refs.ParseOne(w)
		if !ok {
			continue
		}
		t, err := rs.Resolve(ctx, r)
		if err != nil {
			return nil, err
		}
		v, err := view(ctx, tx, people, t, b)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, nil
}

func view(ctx context.Context, tx *workspace.Tx, people *roster.People, t refs.Target, b *budget) (RefView, error) {
	r := t.Ref
	v := RefView{Ref: r.String()}
	call := func(c answer.Call) *answer.Call { return &c }
	switch t.What {
	case refs.Principal:
		p := t.Principal
		groups, err := store.GroupsOf(ctx, tx.Conn, p)
		if err != nil {
			return v, err
		}
		v.What, v.Is = "principal", t.Is()
		if len(groups) > 0 && p.Kind.Agent() {
			v.Is += ", in " + strings.Join(groups, ", ")
		}
		if p.Purpose != "" {
			v.Is += " · " + answer.Clip(p.Purpose, 80)
		}
		v.Call = call(answer.C("look", "", "at", "@"+p.Name))
		return v, nil
	case refs.Group:
		members, err := store.GroupMembers(ctx, tx.Conn, t.Group.Name)
		if err != nil {
			return v, err
		}
		v.What, v.Is = "group", fmt.Sprintf("group, %s", answer.Count(len(members), "member"))
		if t.Group.Purpose != "" {
			v.Is += " · " + answer.Clip(t.Group.Purpose, 80)
		}
		v.Call = call(answer.C("look", "", "at", "@"+t.Group.Name))
		return v, nil
	case refs.Table, refs.Row:
		return tableView(ctx, tx, t, v)
	case refs.Doc:
		return docView(ctx, tx, people, t, v, b)
	case refs.Issue:
		return issueView(tx, t, v)
	case refs.Queue, refs.Item:
		return queueView(tx, t, v)
	case refs.Missing:
		v.What, v.Is = "missing", "names nothing in this workspace"
		if h := t.Hint(); h != "" {
			v.Is += "; " + h
		}
		return v, nil
	}
	return noteView(ctx, tx, people, t, v, b)
}

// noteView is a note, a version of it or lines of it. A note the caller
// may not read is listed without its data, with the call that asks for
// the Grant.
func noteView(ctx context.Context, tx *workspace.Tx, people *roster.People, t refs.Target, v RefView, b *budget) (RefView, error) {
	r, n := t.Ref, t.Note
	d, err := tx.Decide(grants.Read, grants.Item(n.Path))
	if err != nil {
		return v, err
	}
	if !d.Allowed {
		v.What, v.Is = "note", "a note you do not have the Grant to read; its data is not shown"
		fix := answer.AskForGrant(d.Missing)
		v.Call = &fix
		return v, nil
	}
	switch {
	case r.From > 0:
		v.What, v.Version = "lines", n.Version
		full, err := store.NoteByPath(ctx, tx.Conn, n.Path)
		if err != nil {
			return v, err
		}
		lines := markdown.Lines(full.Body)
		if r.From > len(lines) {
			v.Is = fmt.Sprintf("lines %d-%d of note %s, which has only %s", r.From, r.To, n.Path, answer.Lines(len(lines)))
			v.Call = callPtr(answer.C("note", "read", "path", n.Path))
			return v, nil
		}
		to := min(max(r.To, r.From), len(lines))
		v.Is = fmt.Sprintf("%s of note %s, read now from version %d (current)", linesWords(r.From, to), n.Path, n.Version)
		shown, left := b.take(clipAll(lines[r.From-1 : to]))
		v.Data = shown
		if left > 0 {
			v.Cut = fmt.Sprintf("%d more lines past this answer's budget", left)
		}
		v.Call = callPtr(answer.C("note", "read", "path", n.Path, "lines", strings.TrimPrefix(lineRange(r.From, to), "L")))
	case r.VersionTo > 0:
		to := min(r.VersionTo, n.Version)
		from := min(r.Version, to)
		v.What = "change"
		v.Is = fmt.Sprintf("the change from version %d to %d of note %s (current is %d)", from, to, n.Path, n.Version)
		v.Call = callPtr(answer.C("note", "diff", "path", n.Path, "from", itoa(from), "to", itoa(to)))
	case r.Version > 0:
		v.What, v.Version = "version", r.Version
		v.Is = fmt.Sprintf("version %d of note %s (current is %d)", r.Version, n.Path, n.Version)
		if r.Version > n.Version {
			v.Is = fmt.Sprintf("version %d of note %s, which has only reached version %d", r.Version, n.Path, n.Version)
			v.Call = callPtr(answer.C("note", "read", "path", n.Path))
			return v, nil
		}
		v.Call = callPtr(answer.C("note", "read", "path", n.Path, "version", itoa(r.Version)))
	default:
		v.What = "note"
		v.Is = fmt.Sprintf("note %s, version %d, %s, changed by %s %s", n.Path, n.Version, answer.Lines(n.Lines),
			people.Who(tx, n.Author), answer.Ago(tx.Now, n.UpdatedAt))
		v.Call = callPtr(answer.C("note", "read", "path", n.Path))
	}
	return v, nil
}

// tableView is a table's shape or a row's columns, with the record call
// that reads it: the table's describe, or the SELECT of exactly that row.
func tableView(ctx context.Context, tx *workspace.Tx, t refs.Target, v RefView) (RefView, error) {
	v.What = "table"
	v.Call = callPtr(answer.C("record", "describe", "table", t.Table))
	if t.What == refs.Row {
		v.What = "row"
		key, err := refs.RowKey(ctx, tx.Conn, t.Table)
		if err != nil {
			return v, err
		}
		v.Call = callPtr(answer.C("record", "sql", "sql", refs.RowSelect(t.Table, key, t.RowID)))
	}
	d, err := tx.Decide(grants.Read, grants.Table(t.Table))
	if err != nil {
		return v, err
	}
	if !d.Allowed {
		v.Is = "a " + v.What + " of a table you do not have the Grant to read; its data is not shown"
		fix := answer.AskForGrant(d.Missing)
		v.Call = &fix
		return v, nil
	}
	shape, err := tableShape(ctx, tx, t.Table)
	if err != nil {
		return v, err
	}
	if t.What == refs.Table {
		v.Is = fmt.Sprintf("table %s, %s · columns %s", t.Table, answer.Count(shape.rows, "row"), strings.Join(shape.cols, ", "))
		return v, nil
	}
	row, found, err := tableRow(ctx, tx, t.Table, shape, t.RowID)
	if err != nil {
		return v, err
	}
	if !found {
		v.Is = fmt.Sprintf("row %s of table %s, which is not there now", t.RowID, t.Table)
		return v, nil
	}
	v.Is = fmt.Sprintf("row %s of table %s, read now", t.RowID, t.Table)
	v.Data = []string{answer.Clip(row, 300)}
	return v, nil
}

func callPtr(c answer.Call) *answer.Call { return &c }

func clipAll(lines []string) []string {
	out := make([]string, len(lines))
	for i, l := range lines {
		out[i] = answer.Clip(l, maxLineRunes)
	}
	return out
}

// issueView is an issue at a glance: its status, assignee and title, or,
// for a caller who may not read issues, the Grant to ask for.
func issueView(tx *workspace.Tx, t refs.Target, v RefView) (RefView, error) {
	i := t.Issue
	d, err := tx.Decide(grants.Read, grants.Folder(store.FolderIssue))
	if err != nil {
		return v, err
	}
	v.What = "issue"
	if !d.Allowed {
		v.Is = "an issue; you do not have the Grant to read issues"
		fix := answer.AskForGrant(d.Missing)
		v.Call = &fix
		return v, nil
	}
	v.Is = fmt.Sprintf("issue, %s: %q", strings.ReplaceAll(i.Status, "_", " "), answer.Clip(i.Title, 80))
	c := answer.C("issue", "read", "id", fmt.Sprint(i.ID))
	v.Call = &c
	return v, nil
}

// queueView is a queue or an item of one, as the reader's Grant on the
// queue lets it be seen.
func queueView(tx *workspace.Tx, t refs.Target, v RefView) (RefView, error) {
	q := t.Queue.Name
	if t.What == refs.Item {
		q = t.Item.Queue
	}
	d, err := tx.Decide(grants.Read, grants.Folder(store.FolderQueue+q+"/"))
	if err != nil {
		return v, err
	}
	v.What = "queue"
	if t.What == refs.Item {
		v.What = "item"
	}
	if !d.Allowed {
		v.Is = v.What + "; you do not have the Grant to read queue " + q
		fix := answer.AskForGrant(d.Missing)
		v.Call = &fix
		return v, nil
	}
	c := answer.C("queue", "read", "queue", q)
	v.Is = "queue " + q
	if t.What == refs.Item {
		v.Is = fmt.Sprintf("item of queue %s, %s", q, t.Item.State)
		if t.Item.Title != "" {
			v.Is += fmt.Sprintf(": %q", answer.Clip(t.Item.Title, 80))
		}
		c = answer.C("queue", "read", "id", fmt.Sprint(t.Item.ID))
	}
	v.Call = &c
	return v, nil
}
