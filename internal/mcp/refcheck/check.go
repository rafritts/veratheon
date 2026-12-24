// Package refcheck finds and resolves the references in a text, and words
// what it found the same for every write.
package refcheck

import (
	"context"
	"slices"
	"strconv"
	"strings"

	"github.com/rafritts/veratheon/internal/limits"
	"github.com/rafritts/veratheon/internal/mcp/answer"
	"github.com/rafritts/veratheon/internal/refs"
	"github.com/rafritts/veratheon/internal/workspace"
)

const maxChecked = limits.RefsChecked

// References finds and resolves the distinct references in a body, at most
// maxChecked of them; skipped is how many more there were.
func References(ctx context.Context, tx *workspace.Tx, body string) (found []refs.Target, skipped int, err error) {
	return Resolve(ctx, &refs.Resolver{Conn: tx.Conn}, body)
}

// Resolve is References with a reusable resolver.
func Resolve(ctx context.Context, rs *refs.Resolver, body string) (found []refs.Target, skipped int, err error) {
	seen := map[string]bool{}
	for _, r := range refs.Parse(body) {
		key := r.String()
		if seen[key] {
			continue
		}
		seen[key] = true
		if len(found) >= maxChecked {
			skipped++
			continue
		}
		t, err := rs.Resolve(ctx, r)
		if err != nil {
			return nil, 0, err
		}
		if t.Prose() || t.Ref.String() != key && seen[t.Ref.String()] {
			continue
		}
		seen[t.Ref.String()] = true
		found = append(found, t)
	}
	return found, skipped, nil
}

// FoundRefs names the references that resolved, as written, up to three.
func FoundRefs(written []string) string {
	var seen []string
	for _, w := range written {
		if !slices.Contains(seen, w) {
			seen = append(seen, w)
		}
	}
	if len(seen) > 3 {
		return strings.Join(seen[:3], ", ") + " and " + strconv.Itoa(len(seen)-3) + " more found"
	}
	return strings.Join(seen, ", ") + " found"
}

// RefLine lists references with what each is, for a read or a look.
func RefLine(found []refs.Target, skipped int) string {
	var parts []string
	for i, t := range found {
		if i == 10 {
			parts = append(parts, strconv.Itoa(len(found)-10+skipped)+" more")
			skipped = 0
			break
		}
		is := t.Is()
		if t.What == refs.Missing && len(t.Nearest) > 0 {
			is += "; nearest " + t.Nearest[0]
		} else if h := t.Hint(); h != "" {
			is += "; " + h
		}
		parts = append(parts, t.Ref.String()+" ("+is+")")
	}
	if skipped > 0 {
		parts = append(parts, strconv.Itoa(skipped)+" more")
	}
	return strings.Join(parts, " · ")
}

// AbsentRows is the references check's word on row references whose row
// does not currently exist.
func AbsentRows(absent []string) string {
	shown := absent
	if len(shown) > 3 {
		shown = append(shown[:3:3], strconv.Itoa(len(absent)-3)+" more")
	}
	return answer.Count(len(absent), "row") + " not there now (" + strings.Join(shown, " · ") + "; kept as written, and checked again when read)"
}
