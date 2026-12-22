package look

import (
	"context"
	"fmt"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/grants"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/grantcheck"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/note"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/refs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
)

// change is look at a change between two versions, #path v6..v7: who made
// the later version and when, how many lines moved, and the call that
// shows the difference.
func (v *viewer) change(ctx context.Context, t refs.Target, r refs.Ref) (answer.Answer, error) {
	tx := v.tx
	kind, path, cur := "note", t.Note.Path, t.Note.Version
	if t.What == refs.Doc {
		kind, path, cur = "doc", t.Doc.Path, t.Doc.Version
	}
	if refusal, err := grantcheck.Allow(ctx, tx, v.people, grants.Read, grants.Item(path)); err != nil || refusal != nil {
		return answer.Answer{Refusal: refusal}, err
	}
	to := min(r.VersionTo, cur)
	from := min(r.Version, to)
	var b strings.Builder
	fmt.Fprintf(&b, "look: %s  (change of %s %s)", r, kind, path)
	if r.VersionTo > cur {
		fmt.Fprintf(&b, "\n  the %s has only reached version %d; showing %d..%d", kind, cur, from, to)
	}
	var next []answer.Call
	if t.What == refs.Doc {
		a, err := store.DocVersion(ctx, tx.Conn, t.Doc.ID, from)
		if err != nil {
			return answer.Answer{}, err
		}
		z, err := store.DocVersion(ctx, tx.Conn, t.Doc.ID, to)
		if err != nil {
			return answer.Answer{}, err
		}
		fmt.Fprintf(&b, "\n  version %d by %s %s: %s, %s", to, v.people.Who(tx, z.Author), answer.Ago(tx.Now, z.CreatedAt), z.Event, answer.Size(int(z.Size)))
		fmt.Fprintf(&b, "\n  version %d: %s", from, answer.Size(int(a.Size)))
		if a.SHA256 == z.SHA256 {
			b.WriteString("\n  the bytes are the same in both")
		}
		b.WriteString("\n  docs are not diffed: read each version")
		next = []answer.Call{answer.C("doc", "read", "path", path, "version", fmt.Sprint(from)), answer.C("doc", "read", "path", path, "version", fmt.Sprint(to)), answer.C("doc", "history", "path", path)}
	} else {
		a, err := store.NoteVersion(ctx, tx.Conn, t.Note.ID, from)
		if err != nil {
			return answer.Answer{}, err
		}
		z, err := store.NoteVersion(ctx, tx.Conn, t.Note.ID, to)
		if err != nil {
			return answer.Answer{}, err
		}
		added, removed := note.LineCounts(a.Body, z.Body)
		fmt.Fprintf(&b, "\n  version %d by %s %s · %d lines added, %d removed since version %d", to, v.people.Who(tx, z.Author), answer.Ago(tx.Now, z.UpdatedAt), added, removed, from)
		next = []answer.Call{answer.C("note", "diff", "path", path, "from", fmt.Sprint(from), "to", fmt.Sprint(to)), answer.C("note", "history", "path", path)}
	}
	tx.Count(obs.Counts{RowsReturned: 1})
	next = append(next, answer.C("look", "", "at", path))
	return answer.Answer{Body: b.String(), Next: next}, nil
}
