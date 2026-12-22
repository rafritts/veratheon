package comment

import (
	"context"
	"fmt"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/grants"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/markdown"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/roster"
	"github.com/rafritts/veratheon-tyrant/internal/refs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// docView is a doc, a version of it, a change between two versions, or
// lines of its text. A doc the caller may not read is listed without its
// data, with the call that asks for the Grant.
func docView(ctx context.Context, tx *workspace.Tx, people *roster.People, t refs.Target, v RefView, b *budget) (RefView, error) {
	r, d := t.Ref, t.Doc
	dec, err := tx.Decide(grants.Read, grants.Item(d.Path))
	if err != nil {
		return v, err
	}
	if !dec.Allowed {
		v.What, v.Is = "doc", "a doc you do not have the Grant to read; its data is not shown"
		fix := answer.AskForGrant(dec.Missing)
		v.Call = &fix
		return v, nil
	}
	switch {
	case r.From > 0:
		v.What, v.Version = "lines", d.Version
		full, err := store.DocByPath(ctx, tx.Conn, d.Path)
		if err != nil {
			return v, err
		}
		lines := markdown.Lines(full.Text)
		if r.From > len(lines) {
			v.Is = fmt.Sprintf("lines %d-%d of the text of doc %s, which has only %s", r.From, r.To, d.Path, answer.Lines(len(lines)))
			v.Call = callPtr(answer.C("doc", "read", "path", d.Path))
			return v, nil
		}
		to := min(max(r.To, r.From), len(lines))
		v.Is = fmt.Sprintf("%s of the text of doc %s, read now from version %d (current)", linesWords(r.From, to), d.Path, d.Version)
		shown, left := b.take(clipAll(lines[r.From-1 : to]))
		v.Data = shown
		if left > 0 {
			v.Cut = fmt.Sprintf("%d more lines past this answer's budget", left)
		}
		v.Call = callPtr(answer.C("doc", "read", "path", d.Path, "lines", strings.TrimPrefix(lineRange(r.From, to), "L")))
	case r.VersionTo > 0:
		to := min(r.VersionTo, d.Version)
		from := min(r.Version, to)
		v.What = "change"
		v.Is = fmt.Sprintf("the change from version %d to %d of doc %s (current is %d); docs are not diffed", from, to, d.Path, d.Version)
		v.Call = callPtr(answer.C("doc", "history", "path", d.Path))
	case r.Version > 0 && r.Version <= d.Version:
		v.What, v.Version = "version", r.Version
		v.Is = fmt.Sprintf("version %d of doc %s (current is %d)", r.Version, d.Path, d.Version)
		v.Call = callPtr(answer.C("doc", "read", "path", d.Path, "version", itoa(r.Version)))
	case r.Version > 0:
		v.What = "version"
		v.Is = fmt.Sprintf("version %d of doc %s, which has only reached version %d", r.Version, d.Path, d.Version)
		v.Call = callPtr(answer.C("doc", "read", "path", d.Path))
	default:
		v.What = "doc"
		v.Is = fmt.Sprintf("doc %s, version %d, %s, %s, changed by %s %s", d.Path, d.Version, d.Type, answer.Size(int(d.Size)),
			people.Who(tx, d.Author), answer.Ago(tx.Now, d.UpdatedAt))
		if d.Description != "" {
			v.Is += " · " + answer.Clip(d.Description, 80)
		}
		v.Call = callPtr(answer.C("doc", "read", "path", d.Path))
	}
	return v, nil
}
