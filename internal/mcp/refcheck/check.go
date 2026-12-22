// Package refcheck finds and resolves the references in a text as the
// caller may see them, and words what it found the same for every write.
package refcheck

import (
	"context"
	"slices"
	"strconv"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/limits"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/grantcheck"
	"github.com/rafritts/veratheon-tyrant/internal/refs"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// maxChecked bounds the work one write spends resolving references.
const maxChecked = limits.RefsChecked

// References finds and resolves the distinct references in a body, at most
// maxChecked of them; skipped is how many more there were.
func References(ctx context.Context, tx *workspace.Tx, gate *grantcheck.Gate, body string) (found []refs.Target, skipped int, err error) {
	return Resolve(ctx, &refs.Resolver{Conn: tx.Conn, Readable: gate.Readable, Sees: grantcheck.Sees(tx)}, body)
}

// Resolve is References with a resolver the caller keeps, so a call
// that resolves many notes' references (note op=load) loads the names it
// offers as nearest matches once, not once per note.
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
		// "#14 in leads" that names nothing the caller sees is prose; one
		// that does may name what #leads/14 already named.
		if t.Prose() || t.Ref.String() != key && seen[t.Ref.String()] {
			continue
		}
		seen[t.Ref.String()] = true
		found = append(found, t)
	}
	return found, skipped, nil
}

// FoundRefs names the references that resolved, as written, up to three:
// "#issues/1, @scout found", "#a, #b, #c and 2 more found".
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

// RefLine lists references with what each is, for a read or a look:
// "@sales-bot (working bot) · #x (nothing; nearest #y)".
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
// the writer cannot see now: a warning, said the same by every write that
// checks references.
func AbsentRows(absent []string) string {
	shown := absent
	if len(shown) > 3 {
		shown = append(shown[:3:3], strconv.Itoa(len(absent)-3)+" more")
	}
	return answer.Count(len(absent), "row") + " not there that you can read now (" + strings.Join(shown, " · ") + "; kept as written, and checked again when read)"
}
