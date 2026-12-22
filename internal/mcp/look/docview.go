package look

import (
	"context"
	"fmt"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/extract"
	"github.com/rafritts/veratheon-tyrant/internal/grants"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/comment"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/grantcheck"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/itempath"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/locate"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/markdown"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/refs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
)

// doc is the view of a doc, as a note's view is: its facts, what refers to
// it, its handles, sources and open comments, and the calls that read it.
// The doc verb holds the doc itself; look shows only enough to go on. A
// reference to lines of its text quotes them, up to maxQuoted. found is
// false when no live doc is at path.
func (v *viewer) doc(ctx context.Context, path string, r refs.Ref) (a answer.Answer, found bool, err error) {
	tx := v.tx
	d, err := store.DocByPath(ctx, tx.Conn, path)
	if obs.CodeOf(err) == obs.NotFound {
		return answer.Answer{}, false, nil
	}
	if err != nil {
		return answer.Answer{}, false, err
	}
	if refusal, err := grantcheck.Allow(ctx, tx, v.people, grants.Read, grants.Item(path)); err != nil || refusal != nil {
		return answer.Answer{Refusal: refusal}, true, err
	}
	var b strings.Builder
	fmt.Fprintf(&b, "look: %s  (doc)\n  version %d · %s, %s · changed by %s %s", d.Path, d.Version, d.Type,
		answer.Size(int(d.Size)), v.people.Who(tx, d.Author), answer.Ago(tx.Now, d.UpdatedAt))
	if d.Description != "" {
		fmt.Fprintf(&b, "\n  description: %q", answer.Clip(d.Description, 200))
	} else {
		fmt.Fprintf(&b, "\n  description: none · doc op=describe path=%s description=\"…\"", d.Path)
	}
	lines := markdown.Lines(d.Text)
	var next []answer.Call
	switch {
	case !d.HasText:
		b.WriteString("\n  text: not extracted (" + d.TextNote + ")")
	default:
		pages := 0
		for _, l := range lines {
			if n, ok := extract.IsPageMark(l); ok {
				pages = n
			}
		}
		fmt.Fprintf(&b, "\n  text: %s", answer.Lines(len(lines)))
		if pages > 0 {
			b.WriteString(", " + answer.Count(pages, "page"))
		}
	}
	if r.From > 0 && d.HasText {
		quote(&b, r, lines, "doc", d.Path)
		next = append(next, answer.C("doc", "read", "path", d.Path, "lines", fmt.Sprintf("%d-%d", r.From, max(r.From, min(r.To, len(lines))))))
	}
	it := itemRef{kind: "doc", id: d.ID, path: d.Path}
	by, err := v.referredBy(ctx, it)
	if err != nil {
		return answer.Answer{}, true, err
	}
	b.WriteString("\n  what refers to it: " + by)
	if hs, err := v.handlesOn(ctx, it); err != nil {
		return answer.Answer{}, true, err
	} else if hs != "" {
		b.WriteString("\n  handles: " + hs)
	}
	src, err := v.lineage(ctx, it)
	if err != nil {
		return answer.Answer{}, true, err
	}
	b.WriteString("\n  sources: " + src)
	if open, err := comment.OpenOnDoc(ctx, tx.Conn, d.Path); err != nil {
		return answer.Answer{}, true, err
	} else if open > 0 {
		fmt.Fprintf(&b, "\n  comments: %d open · comment op=list on=%s", open, d.Path)
		next = append(next, answer.C("comment", "list", "on", d.Path))
	}
	if r.Version > 0 && r.Version != d.Version {
		fmt.Fprintf(&b, "\n  %s is a past version: doc op=read path=%s version=%d", r, d.Path, r.Version)
		next = append(next, answer.C("doc", "read", "path", d.Path, "version", fmt.Sprint(r.Version)))
	}
	tx.Count(obs.Counts{RowsReturned: 1})
	pl, err := locate.Path(ctx, tx, v.people, d.Path)
	if err != nil {
		return answer.Answer{}, true, err
	}
	if d.HasText {
		next = append([]answer.Call{answer.C("doc", "read", "path", d.Path)}, next...)
	}
	next = append(next, answer.C("doc", "fetch", "path", d.Path), answer.C("doc", "history", "path", d.Path))
	if !strings.HasPrefix(src, "none") {
		next = append(next, answer.C("source", "trace", "item", d.Path))
	}
	next = append(next, answer.LookAt(itempath.FolderOf(d.Path)))
	return answer.Answer{Body: b.String(), Where: pl.String(), Next: next}, true, nil
}

// quote writes the lines a reference to a range names, up to maxQuoted,
// and the call that reads the rest.
func quote(b *strings.Builder, r refs.Ref, lines []string, verbName, path string) {
	if r.From > len(lines) {
		fmt.Fprintf(b, "\n  %s asks for line %d, but the %s has %s", r, r.From, verbName, answer.Lines(len(lines)))
		return
	}
	to := min(max(r.To, r.From), len(lines), r.From+maxQuoted-1)
	fmt.Fprintf(b, "\n  lines %d–%d:", r.From, to)
	for i := r.From; i <= to; i++ {
		b.WriteString("\n    | " + answer.Clip(lines[i-1], 160))
	}
	if to < r.To && to < len(lines) {
		fmt.Fprintf(b, "\n  %d more lines in the range: %s op=read path=%s lines=%d-%d", min(r.To, len(lines))-to, verbName, path, to+1, min(r.To, len(lines)))
	}
}
