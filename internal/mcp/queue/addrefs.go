package queue

import (
	"fmt"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/refcheck"
)

// addRefs is the checked: line's words on the references in every item
// added. One item says its own finding. Several say how many references were
// found over how many items, then each finding that is more than "found"
// with the items it is about ("1 not found (#x); they stay plain text
// (i5)"), so a batch whose references all resolved stays one short line.
// When only the last item's finding was reported, the adder of 13 could not
// tell whether the other 12 were checked.
func addRefs(added []placed) string {
	if len(added) == 1 {
		return added[0].check.finding
	}
	found := map[string]bool{}
	clean := 0
	var findings []string
	items := map[string][]string{}
	for _, p := range added {
		v := p.check
		if v.finding == "" {
			continue
		}
		written := make([]string, len(v.refs))
		for k, t := range v.refs {
			written[k] = t.Ref.String()
		}
		if v.finding == refcheck.FoundRefs(written) {
			clean++
			for _, w := range written {
				found[w] = true
			}
			continue
		}
		if items[v.finding] == nil {
			findings = append(findings, v.finding)
		}
		items[v.finding] = append(items[v.finding], Short(p.id))
	}
	var out []string
	if clean > 0 {
		out = append(out, fmt.Sprintf("%d found across %s", len(found), answer.Count(clean, "item")))
	}
	for _, f := range findings {
		out = append(out, f+" ("+strings.Join(items[f], ", ")+")")
	}
	return strings.Join(out, " · ")
}
