package look

import (
	"context"
	"fmt"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/grants"
	"github.com/rafritts/veratheon-tyrant/internal/limits"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/comment"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/grantcheck"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/itempath"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/locate"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/markdown"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/note"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/queue"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/refcheck"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/refs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
)

// maxQuoted is the most lines look quotes for a reference to a range.
const maxQuoted = 40

// reference answers at=@… or at=#…: the thing itself, at summary size.
func (v *viewer) reference(ctx context.Context, r refs.Ref) (answer.Answer, error) {
	rs := &refs.Resolver{Conn: v.tx.Conn, Readable: v.gate.Readable}
	t, err := rs.Resolve(ctx, r)
	if err != nil {
		return answer.Answer{}, err
	}
	switch t.What {
	case refs.Principal:
		return v.principal(ctx, t.Principal)
	case refs.Group:
		return v.group(ctx, t.Group)
	case refs.Note:
		if e := t.Effective(); e.VersionTo > 0 {
			return v.change(ctx, t, e)
		}
		return v.item(ctx, t.Note, t.Effective())
	case refs.Doc:
		if e := t.Effective(); e.VersionTo > 0 {
			return v.change(ctx, t, e)
		}
		a, _, err := v.doc(ctx, t.Doc.Path, t.Effective())
		return a, err
	case refs.Table:
		return v.table(ctx, t.Table)
	case refs.Row:
		return v.row(ctx, t.Table, t.RowID)
	case refs.Issue:
		return v.issue(ctx, t.Issue)
	case refs.Queue:
		open, _ := queue.States("")
		return queue.Read(ctx, v.tx, t.Queue.Name, open, 0)
	case refs.Item:
		return queue.ReadItem(ctx, v.tx, t.Item.ID)
	}
	ref := &answer.Refusal{Code: obs.NotFound, Why: r.String() + " names nothing in this workspace.", Closest: t.Nearest}
	if len(t.Nearest) > 0 {
		fix := answer.C("look", "", "at", t.Nearest[0])
		ref.Fix = &fix
	}
	return answer.Answer{Refusal: ref, Next: []answer.Call{answer.C("look", "")}}, nil
}

// shortNoteBytes is the most indented text look shows whole. Four bots
// looked at a 2.6 KB pipeline note, got its outline, and read it
// next; under this a note's text costs less than that second call, and the
// facts around it keep the answer within a screen.
const shortNoteBytes = 3 << 10

// item is look at a note: its facts and outline, or a short note's text. A reference
// to a range of lines quotes those lines, up to maxQuoted.
func (v *viewer) item(ctx context.Context, n store.NoteInfo, r refs.Ref) (answer.Answer, error) {
	tx := v.tx
	if refusal, err := grantcheck.Allow(ctx, tx, v.people, grants.Read, grants.Item(n.Path)); err != nil || refusal != nil {
		return answer.Answer{Refusal: refusal}, err
	}
	full, err := store.NoteByPath(ctx, tx.Conn, n.Path)
	if err != nil {
		return answer.Answer{}, err
	}
	first, err := store.NoteVersion(ctx, tx.Conn, n.ID, 1)
	if err != nil {
		return answer.Answer{}, err
	}
	var b strings.Builder
	fmt.Fprintf(&b, "look: %s  (note)\n  version %d · %s, %s · changed by %s %s",
		n.Path, n.Version, answer.Lines(n.Lines), answer.Size(n.Bytes), v.people.Who(tx, n.Author), answer.Ago(tx.Now, n.UpdatedAt))
	if n.Version > 1 {
		fmt.Fprintf(&b, " · created by %s %s", v.people.Who(tx, first.Author), answer.Ago(tx.Now, first.CreatedAt))
	}
	if n.Title != "" {
		fmt.Fprintf(&b, "\n  title: %q", answer.Clip(n.Title, 100))
	}
	hs := markdown.Outline(full.Body)
	indented := "    " + strings.ReplaceAll(strings.TrimRight(full.Body, "\n"), "\n", "\n    ")
	var next []answer.Call
	switch {
	case r.From > 0:
		lines := markdown.Lines(full.Body)
		quote(&b, r, lines, "note", n.Path)
		if r.From <= len(lines) {
			next = append(next, answer.C("note", "read", "path", n.Path, "lines", fmt.Sprintf("%d-%d", r.From, max(r.From, min(r.To, len(lines))))))
		}
	case len(indented) <= shortNoteBytes && strings.TrimSpace(full.Body) != "":
		// A short note is its own outline: its text costs less than the
		// read a bot would make next.
		b.WriteString("\n  text, whole:\n" + indented)
	case len(hs) == 0:
		fmt.Fprintf(&b, "\n  outline: no headings · the text: note op=read path=%s", n.Path)
	default:
		fmt.Fprintf(&b, "\n  outline (the text: note op=read path=%s):\n", n.Path)
		b.WriteString(strings.Join(markdown.RenderOutline(hs, "    "), "\n"))
		// Offer the largest section that fits in one read.
		if n.Lines > limits.ReadLines {
			var big *markdown.Heading
			for i, h := range hs {
				if size := h.To - h.From + 1; size <= limits.ReadLines && (big == nil || size > big.To-big.From+1) {
					big = &hs[i]
				}
			}
			if big != nil {
				next = append(next, answer.C("note", "read", "path", n.Path, "lines", fmt.Sprintf("%d-%d", big.From, big.To)))
			}
		}
	}
	found, skipped, err := refcheck.References(ctx, tx, v.gate, full.Body)
	if err != nil {
		return answer.Answer{}, err
	}
	if len(found) > 0 {
		b.WriteString("\n  references in it: " + refcheck.RefLine(found, skipped))
	}
	it := itemRef{kind: "note", id: n.ID, path: n.Path}
	by, err := v.referredBy(ctx, it)
	if err != nil {
		return answer.Answer{}, err
	}
	b.WriteString("\n  what refers to it: " + by)
	if hs, err := v.handlesOn(ctx, it); err != nil {
		return answer.Answer{}, err
	} else if hs != "" {
		b.WriteString("\n  handles: " + hs)
	}
	src, err := v.lineage(ctx, it)
	if err != nil {
		return answer.Answer{}, err
	}
	b.WriteString("\n  sources: " + src)
	if open, err := comment.OpenOn(ctx, tx.Conn, n.Path); err != nil {
		return answer.Answer{}, err
	} else if open > 0 {
		fmt.Fprintf(&b, "\n  comments: %d open · comment op=list on=%s", open, n.Path)
		next = append(next, answer.C("comment", "list", "on", n.Path))
	}
	if r.Version > 0 && r.Version != n.Version {
		fmt.Fprintf(&b, "\n  %s is a past version: note op=read path=%s version=%d", r, n.Path, r.Version)
		next = append(next, answer.C("note", "read", "path", n.Path, "version", fmt.Sprint(r.Version)))
	}
	tx.Count(obs.Counts{RowsReturned: 1})

	pl, err := locate.Path(ctx, tx, v.people, n.Path)
	if err != nil {
		return answer.Answer{}, err
	}
	recent, err := note.Recent(ctx, tx, v.people, n.ID, n.Version)
	if err != nil {
		return answer.Answer{}, err
	}
	a := answer.Answer{Body: b.String(), Where: pl.String(), Recent: recent}
	a.Next = append([]answer.Call{answer.C("note", "read", "path", n.Path)}, next...)
	a.Next = append(a.Next, answer.C("note", "status", "path", n.Path, "since", fmt.Sprint(n.Version)))
	if !strings.HasPrefix(src, "none") {
		a.Next = append(a.Next, answer.C("source", "trace", "item", n.Path))
	}
	a.Next = append(a.Next, answer.LookAt(itempath.FolderOf(n.Path)))
	return a, nil
}
