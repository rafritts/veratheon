package find

import (
	"fmt"
	"sort"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/itempath"
	"github.com/rafritts/veratheon-tyrant/internal/search"
)

// maxFacets is the most values one facet names.
const maxFacets = 4

// answer is the result as a bot reads it: what was asked and how it was
// read, the hits, where the rest lie, and what was hidden. What was
// searched, and how find reads words, are said only when nothing was
// found: an answer with hits does not need them.
func (res *result) answer() answer.Answer {
	var b strings.Builder
	b.WriteString(res.title())
	if w := res.wordsLine(); w != "" {
		b.WriteString("\n" + w)
	}
	if len(res.related) > 0 {
		b.WriteString("\nalso searched (from " + SynonymsPath + "): " + strings.Join(res.related, " · "))
	}
	a := answer.Answer{}
	for i, h := range res.shown {
		res.render(&b, res.from+i, h)
		if i < 2 {
			a.Next = append(a.Next, h.open())
		}
	}
	if len(res.hits) == 0 {
		res.nothing(&b, &a)
	} else if len(res.shown) == 0 {
		fmt.Fprintf(&b, "\nno hits from %d: there are %d", res.from, len(res.lineup))
		a.Next = append(a.Next, res.s.r.call("from", ""))
	}
	if res.to < len(res.lineup) && len(res.shown) > 0 {
		a.Next = append(a.Next, res.s.r.call("from", fmt.Sprint(res.to+1)))
	}
	if len(res.lineup) > len(res.shown) {
		b.WriteString(res.facets(&a))
	}
	if len(res.hits) == 0 {
		b.WriteString("\n" + res.searched())
	}
	if line := res.guestsLine(&a); line != "" {
		b.WriteString("\n" + line)
	}
	ask, asking := res.askFor()
	if line := res.hiddenLine(asking); line != "" {
		b.WriteString("\n" + line)
		if asking {
			a.Next = append(a.Next, ask)
		}
	}
	a.Body = b.String()
	return a
}

// title is the first line: the query, the count, and the page. With more
// than one word, how many hits hold them all (holdingTitle); with words too common to
// narrow, the count is of the hits holding the rare ones.
func (res *result) title() string {
	r := res.s.r
	var parts []string
	if r.q != "" {
		parts = append(parts, fmt.Sprintf("find %q", r.q))
	} else {
		parts = append(parts, "find")
	}
	parts = append(parts, res.scope()...)
	n := len(res.hits)
	if n > 0 && res.wordsUsed() > 1 {
		parts = append(parts, res.holdingTitle()...)
	}
	count := plural(n, "hit", "hits")
	if res.anyCommon() && n > 0 {
		count = plural(n, "holds the rare ones", "hold the rare ones")
	}
	switch {
	case n == 0:
		parts = append(parts, "no hits you may read")
	case len(res.shown) == len(res.lineup) || len(res.shown) == 0:
		parts = append(parts, count)
	default:
		showing := fmt.Sprintf("showing %d–%d", res.from, res.to)
		if len(res.lineup) < n {
			showing += fmt.Sprintf(" of %d", len(res.lineup))
		}
		parts = append(parts, count, showing)
	}
	if folded := n - len(res.lineup); folded > 0 {
		parts = append(parts, plural(folded, "titled alike folded", "titled alike folded"))
	}
	if n > 1 && r.sort != sortBest {
		parts = append(parts, "by "+r.sort)
	}
	if k := res.s.leftOut; k > 0 {
		parts = append(parts, plural(k, "comment or desk request left out (kind=comment lists them)", "comments and desk requests left out (kind=comment lists them)"))
	}
	return strings.Join(parts, " · ")
}

func (res *result) anyCommon() bool {
	for _, m := range res.matches {
		if m.common {
			return true
		}
	}
	return false
}

// scope is the filters, as the bot set them.
func (res *result) scope() []string {
	r := res.s.r
	var out []string
	add := func(name, v string) {
		if v != "" {
			out = append(out, name+" "+v)
		}
	}
	add("kind", r.kindsAsSent)
	add("area", r.area)
	add("under", strings.Join(r.under, ","))
	add("not under", strings.Join(r.notUnder, ","))
	if r.current {
		out = append(out, "current only")
	}
	if r.versions.op != "" {
		add("versions", r.versions.String())
	}
	add("table", r.table)
	add("author", r.author)
	add("since", r.sinceText)
	add("before", r.beforeText)
	add("in", strings.Join(r.in, ","))
	for _, t := range r.any {
		add("any", t.Text)
	}
	for _, t := range r.not {
		add("not", t.Text)
	}
	switch r.changed {
	case "yes":
		out = append(out, "changed since first written")
	case "no":
		out = append(out, "never changed")
	}
	return out
}

// wordsLine says how the words were read: how many hits each is in, the
// words too common to narrow, what was left out, read as another spelling
// or found inside names. A word no hit holds is said to be in nothing only
// when nothing the caller may read holds it, filters or not; one the
// filters left out is said to be outside them; what find cannot search
// is named beside a word in nothing.
func (res *result) wordsLine() string {
	q := res.s.r.query
	if len(res.matches) == 0 && len(q.Ignored) == 0 && len(q.Operators) == 0 {
		return ""
	}
	var parts, common, none, outside, fixed, partial []string
	for i, m := range res.matches {
		n := res.holding(i)
		switch {
		case m.fixed != "":
			fixed = append(fixed, fmt.Sprintf("%s read as %s (%d)", m.fixed, m.term.Words[0], n))
		case m.partial:
			partial = append(partial, fmt.Sprintf("%q inside names (%d)", m.term.Text, n))
		case m.common:
			common = append(common, fmt.Sprintf("%s %d", m.term.Text, m.df))
		case n == 0 && m.rowCommon:
			common = append(common, fmt.Sprintf("%s %d+ rows", m.term.Text, m.rowsDF))
		case n == 0 && res.outside[i]:
			outside = append(outside, m.term.Text)
		case n == 0:
			none = append(none, m.term.Text)
		default:
			parts = append(parts, fmt.Sprintf("%s %d%s%s", m.term.Text, n, readAs(m.term), formsNote(m.term)))
		}
	}
	var sections []string
	add := func(lead string, items []string, sep string) {
		if len(items) > 0 {
			sections = append(sections, lead+strings.Join(items, sep))
		}
	}
	add("", parts, " · ")
	add("", fixed, " · ")
	add("", partial, " · ")
	add("too common to narrow: ", common, " · ")
	if len(none) > 0 && res.unsearched != "" {
		none[len(none)-1] += " (" + res.unsearched + ")"
	}
	add("in nothing you may read: ", none, ", ")
	add("only outside "+res.filterNames()+": ", outside, ", ")
	add("ignored: ", q.Ignored, ", ")
	add("", operatorNotes(q.Operators), " · ")
	add(fmt.Sprintf("past the first %d words, left out: ", len(res.matches)), q.Dropped, ", ")
	if !res.s.rowsAsked() && res.s.r.inRows() && res.s.r.wants(kindRow) && len(res.matches) > 0 {
		sections = append(sections, "rows not searched: under, author, since, before, changed and versions apply to items only")
	}
	return "words: " + strings.Join(sections, " | ")
}

// operatorNotes says once of each of OR, AND and NOT written in capitals
// that find does not read it, and what does the same.
func operatorNotes(ops []string) []string {
	var out []string
	for _, o := range ops {
		switch o {
		case "OR":
			out = append(out, "OR is not read; use any=[…]")
		case "AND":
			out = append(out, "AND is not read; every word counts")
		case "NOT":
			out = append(out, "NOT is not read; use not=[…]")
		}
	}
	return out
}

// readAs says how an identifier's start was read: "a91f3e2*".
func readAs(t search.Term) string {
	if !t.Begun {
		return ""
	}
	return " (read as " + t.Words[0] + "*)"
}

// formsNote names a few of the other forms a word matched: "(+cancelled,
// cancels)".
func formsNote(t search.Term) string {
	var other []string
	for _, f := range t.Forms {
		if f != t.Words[0] && len(other) < 3 {
			other = append(other, f)
		}
	}
	if len(other) == 0 {
		return ""
	}
	return " (+" + strings.Join(other, ", ") + ")"
}

// facets says where the hits not shown lie, on one line: by kind when
// there are several, by area, by folder or table; and offers the narrower
// search the biggest share would make.
func (res *result) facets(a *answer.Answer) string {
	kinds, areas, places := map[string]int{}, map[string]int{}, map[string]int{}
	for _, h := range res.hits {
		kinds[h.kind]++
		if h.area != "" {
			areas[h.area]++
		}
		switch {
		case h.rows != nil:
			places["#"+h.rows.table]++
		case h.e.Kind == kindNote || h.e.Kind == kindDoc:
			if f := itempath.FolderOf(h.e.Name); f != "" {
				places[f]++
			}
		}
	}
	r := res.s.r
	var parts []string
	if len(kinds) > 1 {
		parts = append(parts, "kind "+top(kinds))
	}
	if len(areas) > 1 && r.area == "" {
		parts = append(parts, "area "+top(areas))
	}
	if len(places) > 1 {
		parts = append(parts, "folder "+top(places))
	}
	if k := topKey(kinds); len(kinds) > 1 && len(r.kinds) == 0 {
		a.Next = append(a.Next, r.call("kind", k, "from", ""))
	} else if f := topKey(places); len(places) > 1 && strings.HasSuffix(f, "/") && len(r.under) == 0 {
		a.Next = append(a.Next, r.call("under", f, "from", ""))
	}
	if len(parts) == 0 {
		return ""
	}
	return "\nall hits by " + strings.Join(parts, " | ")
}

func top(m map[string]int) string {
	keys := sortedKeys(m)
	var parts []string
	for i, k := range keys {
		if i == maxFacets {
			parts = append(parts, fmt.Sprintf("%d more", len(keys)-maxFacets))
			break
		}
		parts = append(parts, fmt.Sprintf("%s %d", k, m[k]))
	}
	return strings.Join(parts, " · ")
}

func topKey(m map[string]int) string {
	if keys := sortedKeys(m); len(keys) > 0 {
		return keys[0]
	}
	return ""
}

func sortedKeys(m map[string]int) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		if m[keys[i]] != m[keys[j]] {
			return m[keys[i]] > m[keys[j]]
		}
		return keys[i] < keys[j]
	})
	return keys
}
