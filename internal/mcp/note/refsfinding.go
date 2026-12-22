package note

import (
	"slices"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/refcheck"
	"github.com/rafritts/veratheon-tyrant/internal/refs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
)

// refsFinding is what the checked: line says about stored references:
// "#general/plan, @sales-bot found", "#general/plan found, 1 not found
// (#finance/q4-sumary; nearest: #finance/q4-summary)", and "" when the
// text has none: a receipt says nothing of references it did not find,
// and names the ones it did. absent are row references whose
// row the writer cannot see now: not there, or in a table it may not
// read, said the same way.
func refsFinding(rows []store.StoredRef, nearest map[string]string, absent []string, skipped int) string {
	if len(rows) == 0 {
		return ""
	}
	var ok []string
	var missing []store.StoredRef
	for _, r := range rows {
		switch {
		case !r.Resolved && refs.Placeholder(r.Written):
			// Template text such as #id, not a name that was missed.
		case !r.Resolved:
			missing = append(missing, r)
		case !slices.Contains(absent, r.Written):
			ok = append(ok, r.Written)
		}
	}
	var parts []string
	if len(ok) > 0 {
		parts = append(parts, refcheck.FoundRefs(ok))
	}
	if len(absent) > 0 {
		parts = append(parts, refcheck.AbsentRows(absent))
	}
	if len(missing) > 0 {
		var shown []string
		for i, r := range missing {
			if i == 3 {
				shown = append(shown, itoa(len(missing)-3)+" more")
				break
			}
			p := r.Written
			if h := nearest[r.Written]; h != "" {
				p += "; " + h
			}
			shown = append(shown, p)
		}
		parts = append(parts, itoa(len(missing))+" not found ("+strings.Join(shown, " · ")+")")
	}
	if skipped > 0 {
		parts = append(parts, itoa(skipped)+" more not checked")
	}
	return strings.Join(parts, ", ")
}
