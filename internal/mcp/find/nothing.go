package find

import (
	"context"
	"fmt"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/grants"
	"github.com/rafritts/veratheon-tyrant/internal/limits"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/store"
)

// A search that finds nothing must not read as "there is nothing" when
// it is not so, nor leave the bot with no move: a bot told "nothing"
// took it as the answer when the hits were closed to it. It says which
// words matched nothing and the index's own words nearest them, what a
// looser search finds, what was searched and what cannot be, and where
// matches were hidden.

// looser is the same search with its filters dropped, and what it found.
type looser struct {
	n    int
	call answer.Call
}

// nearWord is a word that matched nothing and the index's words nearest it.
type nearWord struct {
	word string
	near []string
}

// searchedKinds is the order the searched: line names kinds in.
var searchedKinds = []string{kindNote, kindDoc, kindTable, kindPointer, kindBot, kindGroup, kindComment, kindDesk, kindIssue, kindItem}

// searched says what the index holds, so a bot knows what "nothing" covers.
func (res *result) searched() string {
	var parts []string
	for _, k := range searchedKinds {
		n := res.counts[k]
		if n == 0 || (res.s.visitor() && teamOnly(k)) {
			continue
		}
		name := k
		switch k {
		case kindDesk:
			name = "desk request"
		case kindItem:
			name = "queue item"
		case kindTable:
			parts = append(parts, fmt.Sprintf("%s (%s)", plural(n, "table", "tables"), plural(int(res.rowsHeld), "row", "rows")))
			continue
		}
		parts = append(parts, plural(n, name, name+"s"))
	}
	out := "searched: " + strings.Join(parts, " · ") + " (what you may read of them)"
	if len(res.tooBig) > 0 {
		out += fmt.Sprintf(" | rows not indexed, each table over %d rows: %s", limits.SearchTableRows, strings.Join(res.tooBig, ", "))
	}
	return out
}

// hiddenLine counts the matches the caller holds no Grant for, by area,
// never naming them. When they matter (asking: one would rank above every
// hit shown), it also counts them by rare word and says who answers for
// the area holding the most (res.hiddenWho).
func (res *result) hiddenLine(asking bool) string {
	h := res.closed
	n := h.total()
	if n == 0 {
		return ""
	}
	areas := sortedKeys(h.areas)
	var parts []string
	for i, a := range areas {
		if i == 3 {
			parts = append(parts, fmt.Sprintf("%d more areas", len(areas)-3))
			break
		}
		parts = append(parts, fmt.Sprintf("%s %d", areaName(a), h.areas[a]))
	}
	line := fmt.Sprintf("hidden: %d you hold no Grant to read, counted and never shown · %s", n, strings.Join(parts, " · "))
	if !asking {
		return line
	}
	if words := res.hiddenWords(); len(words) > 0 {
		line += " | by word: " + strings.Join(words, " · ")
	}
	if res.hiddenWho != "" {
		line += " | " + res.hiddenWho
	}
	return line
}

func areaName(a string) string {
	if a == "" {
		return "outside any area"
	}
	return "area " + a
}

// hiddenWords is each rare word's hidden matches and the area holding most
// of them, when the query has more than one rare word: "penetration 2 in
// security".
func (res *result) hiddenWords() []string {
	rare := 0
	for _, m := range res.matches {
		if !m.common && (m.df > 0 || m.inRows()) {
			rare++
		}
	}
	if rare < 2 {
		return nil
	}
	var out []string
	for i, m := range res.matches {
		byArea := res.closed.words[i]
		if m.common || len(byArea) == 0 {
			continue
		}
		total := 0
		for _, k := range byArea {
			total += k
		}
		top := sortedKeys(byArea)[0]
		where := " in " + strings.TrimPrefix(areaName(top), "area ")
		if len(byArea) > 1 {
			where += fmt.Sprintf(" (%d)", byArea[top])
		}
		out = append(out, fmt.Sprintf("%s %d%s", m.term.Text, total, where))
	}
	return out
}

// hiddenAbout says who answers for the area holding the most hidden
// matches, and which groups hold a Grant there: who to ask.
func (res *result) hiddenAbout(ctx context.Context) error {
	s := res.s
	areas := sortedKeys(res.closed.areas)
	if len(areas) == 0 || areas[0] == "" {
		return nil
	}
	a, ok := s.areas[areas[0]]
	if !ok {
		return nil
	}
	c, _, err := store.CustodyOfPath(ctx, s.tx.Conn, a.Folder)
	if err != nil {
		return err
	}
	who := fmt.Sprintf("%s: custodian %s", a.Name, s.people.Custodian(s.tx, c.Custodian))
	groups, err := store.GroupsHolding(ctx, s.tx.Conn, a.Name, a.Folder)
	if err != nil {
		return err
	}
	if len(groups) > 0 && !s.visitor() {
		who += ", Grant held by " + strings.Join(groups, ", ")
	}
	res.hiddenWho = who
	return nil
}

// askFor is the desk call that asks for read on the area holding the most
// hidden matches, offered once, and only when a hidden match would rank
// above every hit shown: a Grant is worth asking for when what it opens
// answers better than what is already readable.
func (res *result) askFor() (answer.Call, bool) {
	h := res.closed
	if h.total() == 0 {
		return answer.Call{}, false
	}
	best := 0.0
	for _, x := range res.hits {
		best = max(best, x.rank)
	}
	if len(res.hits) > 0 && h.best <= best {
		return answer.Call{}, false
	}
	areas := sortedKeys(h.areas)
	want := "read on area " + areas[0]
	if areas[0] == "" {
		want = "read on what matched " + res.s.r.q
	}
	return answer.AskForGrant(want), true
}

// explainNothing gathers what an empty answer offers: near spellings, the
// count a looser search would find, and the docs whose text cannot be
// searched.
func (res *result) explainNothing(ctx context.Context) error {
	s := res.s
	for _, m := range res.matches {
		if m.fixed != "" || m.partial || len(m.term.Words) != 1 {
			continue
		}
		words, err := s.nearWords(ctx, m.term, 3)
		if err != nil {
			return err
		}
		if len(words) > 0 {
			res.near = append(res.near, nearWord{word: m.term.Text, near: words})
		}
	}
	if r := s.r; r.filtered() || len(r.in) > 0 || len(r.any) > 0 || len(r.not) > 0 {
		loose := request{q: r.q, query: r.query, sort: sortBest, limit: r.limit, from: 1, pairs: []string{"q", r.q}}
		if r.q != "" {
			s2 := *s
			s2.r, s2.authors = loose, nil
			terms, err := s2.inflect(ctx, loose.query.Terms)
			if err != nil {
				return err
			}
			ms, err := s2.matched(ctx, terms)
			if err != nil {
				return err
			}
			items, _, err := s2.items(ctx, ms, nil, "")
			if err != nil {
				return err
			}
			rows, _, _, err := s2.rows(ctx, ms, "")
			if err != nil {
				return err
			}
			if n := len(items) + len(rows); n > 0 {
				res.looser = &looser{n: n, call: loose.call("q", r.q)}
			}
		}
	}
	docs, err := store.AllSearchEntries(ctx, s.tx.Conn, kindDoc)
	if err != nil {
		return err
	}
	for _, d := range docs {
		if littleDoc(d) {
			if s.visitor() {
				res.blind = append(res.blind, d)
				continue
			}
			if ok, err := s.gate.Readable(d.Name); err != nil {
				return err
			} else if ok {
				res.blind = append(res.blind, d)
			}
		}
	}
	return nil
}

// nothing writes the help an empty answer gives.
func (res *result) nothing(b *strings.Builder, a *answer.Answer) {
	if len(res.near) > 0 {
		var near []string
		for _, n := range res.near {
			near = append(near, n.word+" → "+strings.Join(n.near, ", "))
		}
		b.WriteString("\nnear spellings in this workspace: " + strings.Join(near, " · "))
	}
	if res.looser != nil {
		fmt.Fprintf(b, "\nwithout kind, area, under, table, author, since, before, changed, in, any and not: %s", plural(res.looser.n, "hit", "hits"))
		a.Next = append(a.Next, res.looser.call)
	}
	if len(res.blind) > 0 {
		names := make([]string, 0, 3)
		for i, d := range res.blind {
			if i == 3 {
				names = append(names, fmt.Sprintf("%d more", len(res.blind)-3))
				break
			}
			names = append(names, d.Name)
		}
		fmt.Fprintf(b, "\nblind spots: %s with little or no text to search, so a word in them is not found: %s",
			plural(len(res.blind), "doc", "docs"), strings.Join(names, " · "))
	}
	b.WriteString("\nhow find reads words: a word matches itself and its endings (invoice, invoices, invoiced); rarer words count more; \"quotes\" match a phrase exactly; ab* matches words that begin ab; fewer, plainer words find more")
	// Offered only when the words are nowhere: a hidden match shows the
	// workspace does say it this way.
	if len(res.related) == 0 && !res.s.synonymsHeld && !res.s.visitor() && res.closed.total() == 0 {
		b.WriteString(res.synonymsHint(a))
	}
	a.Next = append(a.Next, answer.LookAt(""))
}

// synonymsHint offers the synonyms Convention when there is none: the
// call that writes it, to a caller who may write in library/; to others
// the desk request that asks for it.
func (res *result) synonymsHint(a *answer.Answer) string {
	s := res.s
	word := s.r.q
	if len(res.matches) > 0 {
		word = res.matches[0].term.Text
	}
	if s.tx.May(grants.Write, grants.Item(SynonymsPath)) {
		a.Next = append(a.Next, answer.C("note", "write", "path", SynonymsPath, "body", word+" = …"))
		return "\nno " + SynonymsPath + " Convention yet: one line per set (refund = money back, chargeback) teaches find this workspace's other words"
	}
	a.Next = append(a.Next, answer.C("desk", "file", "ask", "Please start "+SynonymsPath+": find has no other words for "+word))
	return "\nno " + SynonymsPath + " Convention yet: the librarian writes it; a desk request asks for it"
}
