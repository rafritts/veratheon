package look

import (
	"context"
	"fmt"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/grants"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/grantcheck"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
)

// A bot often holds a name that is not a path here: a pointer's name
// (pr-1042), or a path from before the work moved in (an old file name a
// note keeps as its source, or where a note was before it moved). look
// answers those too, before it says there is nothing.

// pointer is look at a pointer's name: where the thing lives, and the call
// that traces what was made from it. ok is false when no live pointer
// goes by the name.
func (v *viewer) pointer(ctx context.Context, name string) (answer.Answer, bool, error) {
	p, err := store.PointerByName(ctx, v.tx.Conn, name)
	if obs.CodeOf(err) == obs.NotFound || (err == nil && p.Removed) {
		return answer.Answer{}, false, nil
	} else if err != nil {
		return answer.Answer{}, false, err
	}
	a, err := store.AreaByName(ctx, v.tx.Conn, p.Area)
	if err != nil && obs.CodeOf(err) != obs.NotFound {
		return answer.Answer{}, false, err
	}
	if refusal, err := grantcheck.Allow(ctx, v.tx, v.people, grants.Read, grants.Folder(a.Folder)); err != nil || refusal != nil {
		return answer.Answer{Refusal: refusal}, true, err
	}
	var b strings.Builder
	fmt.Fprintf(&b, "look: %s  (pointer, area %s, put here by %s %s)", p.Name, p.Area, v.people.Who(v.tx, p.MadeBy), answer.Ago(v.tx.Now, p.MadeAt))
	fmt.Fprintf(&b, "\n  lives in: %s, at %s (Veratheon never fetches it)", p.System, p.Address)
	if p.Description != "" {
		b.WriteString("\n  " + p.Description)
	}
	return answer.Answer{Body: b.String(), Next: []answer.Call{
		answer.C("source", "trace", "item", p.Name),
		answer.LookAt(a.Folder),
	}}, true, nil
}

// former is look at a path nothing is at now, but something was: the
// notes and docs that moved from it or name it as their source, those the
// caller may read by name, the rest counted. ok is false when there are
// none.
func (v *viewer) former(ctx context.Context, path string) (answer.Answer, bool, error) {
	list, err := store.FormerHolders(ctx, v.tx.Conn, path)
	if err != nil || len(list) == 0 {
		return answer.Answer{}, false, err
	}
	var lines []string
	var next []answer.Call
	hidden := 0
	for _, f := range list {
		ok, err := v.gate.Readable(f.Path)
		if err != nil {
			return answer.Answer{}, false, err
		}
		if !ok {
			hidden++
			continue
		}
		how := "moved from there"
		if !f.Moved {
			how = "made from it (its declared source)"
		}
		lines = append(lines, fmt.Sprintf("\n  %s · %s %s", f.Path, f.Kind, how))
		if len(next) < 3 {
			next = append(next, answer.LookAt(f.Path))
		}
	}
	var b strings.Builder
	fmt.Fprintf(&b, "look: nothing is at %s now; it is an old path of what is here:", path)
	for _, l := range lines {
		b.WriteString(l)
	}
	if hidden > 0 {
		fmt.Fprintf(&b, "\n  and %s you hold no Grant to read", answer.Count(hidden, "item"))
	}
	return answer.Answer{Body: b.String(), Next: next}, true, nil
}
