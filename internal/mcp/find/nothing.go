package find

import (
	"context"
	"fmt"
	"strings"

	"github.com/rafritts/veratheon/internal/limits"
	"github.com/rafritts/veratheon/internal/mcp/answer"
	"github.com/rafritts/veratheon/internal/store"
)

// A search that finds nothing must not leave the caller with no move: it
// says which words matched nothing and the index's own words nearest them,
// what a looser search finds, and what was searched and what cannot be.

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
var searchedKinds = []string{kindNote, kindDoc, kindTable, kindPointer, kindComment, kindIssue, kindItem}

// searched says what the index holds, so a caller knows what "nothing" covers.
func (res *result) searched() string {
	var parts []string
	for _, k := range searchedKinds {
		n := res.counts[k]
		if n == 0 {
			continue
		}
		name := k
		switch k {
		case kindItem:
			name = "queue item"
		case kindTable:
			parts = append(parts, fmt.Sprintf("%s (%s)", plural(n, "table", "tables"), plural(int(res.rowsHeld), "row", "rows")))
			continue
		}
		parts = append(parts, plural(n, name, name+"s"))
	}
	out := "searched: " + strings.Join(parts, " · ")
	if len(res.tooBig) > 0 {
		out += fmt.Sprintf(" | rows not indexed, each table over %d rows: %s", limits.SearchTableRows, strings.Join(res.tooBig, ", "))
	}
	return out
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
			items, err := s2.items(ctx, ms, nil, "")
			if err != nil {
				return err
			}
			rows, _, err := s2.rows(ctx, ms, "")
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
			res.blind = append(res.blind, d)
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
	if len(res.related) == 0 && !res.s.synonymsHeld {
		b.WriteString(res.synonymsHint(a))
	}
	a.Next = append(a.Next, answer.LookAt(""))
}

// synonymsHint offers the synonyms Convention when there is none: the call
// that writes it.
func (res *result) synonymsHint(a *answer.Answer) string {
	word := res.s.r.q
	if len(res.matches) > 0 {
		word = res.matches[0].term.Text
	}
	a.Next = append(a.Next, answer.C("note", "write", "path", SynonymsPath, "body", word+" = …"))
	return "\nno " + SynonymsPath + " Convention yet: one line per set (refund = money back, chargeback) teaches find this workspace's other words"
}
