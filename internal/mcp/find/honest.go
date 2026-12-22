package find

import (
	"context"
	"fmt"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/search"
	"github.com/rafritts/veratheon-tyrant/internal/store"
)

// A word no hit holds is not thereby in nothing. The filters may have
// left out what holds it, or it may lie where find cannot read words:
// rows of a table too big to index, a doc with no text. The words line
// says which, so a bot can trust "in nothing you may read": a false
// "nothing" for a customer's name made every negative answer suspect.

// explainWords sorts the words no hit holds into those outside the
// filters and those in nothing, and says what find could not search.
func (res *result) explainWords(ctx context.Context) error {
	s := res.s
	res.outside = map[int]bool{}
	var none bool
	for i, m := range res.matches {
		if m.fixed != "" || m.partial || m.common || m.rowCommon || res.holding(i) > 0 {
			continue
		}
		if s.r.narrowed() {
			ok, err := s.looseReadable(ctx, m.term)
			if err != nil {
				return err
			}
			if ok {
				res.outside[i] = true
				continue
			}
		}
		none = true
	}
	if !none {
		return nil
	}
	return res.unsearchable(ctx)
}

// narrowed says whether anything but q decides what a search reads:
// filters, in=, any= or not=.
func (r request) narrowed() bool {
	return r.filtered() || len(r.in) > 0 || len(r.any) > 0 || len(r.not) > 0
}

// looseReadable says whether the one term, with no filter, shows the
// caller anything.
func (s *searcher) looseReadable(ctx context.Context, t search.Term) (bool, error) {
	s2 := *s
	s2.r = request{q: t.Text, query: search.Query{Terms: []search.Term{t}}, sort: sortBest, limit: s.r.limit, from: 1}
	s2.authors = nil
	ms, err := s2.matched(ctx, []search.Term{t})
	if err != nil {
		return false, err
	}
	items, _, err := s2.items(ctx, ms, nil, "")
	if err != nil || len(items) > 0 {
		return len(items) > 0, err
	}
	rows, _, _, err := s2.rows(ctx, ms, "")
	return len(rows) > 0, err
}

// unsearchable names what a word in nothing may still be in: the rows of
// tables too big to index, and the docs the caller may read with little
// or no text.
func (res *result) unsearchable(ctx context.Context) error {
	s := res.s
	var parts []string
	big := 0
	for _, t := range s.indexed {
		if t.State == store.RowsTooBig && s.tableReadable(t.Name) {
			big++
		}
	}
	if big > 0 {
		parts = append(parts, fmt.Sprintf("rows of %s too big to index", plural(big, "table", "tables")))
	}
	docs, err := store.AllSearchEntries(ctx, s.tx.Conn, kindDoc)
	if err != nil {
		return err
	}
	little := 0
	for _, d := range docs {
		if !littleDoc(d) {
			continue
		}
		if ok, err := s.gate.Readable(d.Name); err != nil {
			return err
		} else if ok || s.visitor() {
			little++
		}
	}
	if little > 0 {
		parts = append(parts, fmt.Sprintf("%s with little or no text", plural(little, "doc", "docs")))
	}
	if len(parts) > 0 {
		res.unsearched = "not searchable: " + strings.Join(parts, ", ")
	}
	return nil
}

// filterNames is the arguments that narrowed the search, as the words
// line names them.
func (res *result) filterNames() string {
	r := res.s.r
	var out []string
	add := func(name string, set bool) {
		if set {
			out = append(out, name)
		}
	}
	add("kind", len(r.kinds) > 0)
	add("area", r.area != "")
	add("under", len(r.under) > 0 || len(r.notUnder) > 0)
	add("current", r.current)
	add("table", r.table != "")
	add("author", r.author != "")
	add("since", !r.since.IsZero())
	add("before", !r.before.IsZero())
	add("changed", r.changed != "")
	add("versions", r.versions.op != "")
	add("in", len(r.in) > 0)
	add("any", len(r.any) > 0)
	add("not", len(r.not) > 0)
	return strings.Join(out, ", ")
}
