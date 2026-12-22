package find

import (
	"strings"
)

// Items made from one template share a title ("FAQ: Can I set break rules
// per driver?" five times over, in five folders), and a page of them says
// one thing ten times. Hits titled alike fold into the best of them, which
// says how many more there are; they still count in the total and in
// where the hits lie.

// fold orders the lineup the page is cut from: each hit once, but a note
// or doc whose title another note or doc above it has already shown is
// folded into that one.
func (res *result) fold() {
	res.lineup = res.lineup[:0]
	res.alike = map[int]int{}
	first := map[string]int{}
	for i, h := range res.hits {
		key := alikeKey(h)
		if key == "" {
			res.lineup = append(res.lineup, i)
			continue
		}
		if at, ok := first[key]; ok {
			res.alike[at]++
			continue
		}
		first[key] = i
		res.lineup = append(res.lineup, i)
	}
}

// alikeKey is what hits titled alike share: kind and folded title; "" for
// a hit that never folds (rows, tables, bots, talk, or no title).
func alikeKey(h hit) string {
	if h.rows != nil || (h.e.Kind != kindNote && h.e.Kind != kindDoc) {
		return ""
	}
	title := strings.Join(strings.Fields(strings.ToLower(h.e.Title)), " ")
	if title == "" {
		return ""
	}
	return h.kind + " " + title
}
