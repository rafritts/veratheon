package find

import (
	"context"
	"math"

	"github.com/rafritts/veratheon-tyrant/internal/limits"
	"github.com/rafritts/veratheon-tyrant/internal/search"
	"github.com/rafritts/veratheon-tyrant/internal/store"
)

// Ranking by rarity. A word held by a few items says much about a hit; a
// word held by thousands ("after", "customer", a team's stock sentences)
// says almost nothing, and before this a long question was ranked by its
// commonest words (13,081 hits for a pen-test question, ranked by "2026"
// and "test"). Each word is weighed by its inverse
// document frequency. A word held by more than one item in commonShare
// (and more than commonFloor) is too common to narrow: the hits are the
// items holding the rarer words, the common ones only order them, and the
// answer says which words were too common.

const (
	commonFloor = 50
	commonShare = 20
	// commonWeight is how much of its rarity a common word still counts.
	commonWeight = 0.25
	// Where a word is found: in a name, title or extra (sources, old
	// paths, columns) it counts double. A row counts its words by their
	// rarity among rows, which already sets a word in a few of half a
	// million rows above one in a few of twenty thousand notes.
	weightTitle = 2.0
	// anchorWeight is how much a word of the path a comment is on counts
	// for the comment: beside it, never as much as its own words.
	anchorWeight = 0.5
)

// idf is a word's rarity in an index of n items, df of which hold it.
func idf(n, df int) float64 {
	if df <= 0 {
		return 0
	}
	return math.Log(1 + (float64(n)-float64(df)+0.5)/(float64(df)+0.5))
}

// commonAt is how many items must hold a word for it to be too common.
func commonAt(n int) int { return max(commonFloor, n/commonShare) }

// rowCommonAt is the same of rows, never past the rows a term's count
// reads: a rare word's count by table is then always whole.
func rowCommonAt(n int64) int64 {
	return min(max(commonFloor, n/commonShare), int64(limits.SearchRowsCounted))
}

// matched is the terms run against the index and narrowed: what readable
// and a looser search use.
func (s *searcher) matched(ctx context.Context, terms []search.Term) ([]match, error) {
	ms, err := s.matchTerms(ctx, terms)
	if err != nil {
		return nil, err
	}
	s.weighRows(ms)
	return ms, s.narrow(ctx, ms)
}

// weighRows weighs each term by its rarity among the indexed rows. A word
// held by rows alone (a customer's name in an accounts table) is as much
// a part of the query as one held by notes: before this it weighed
// nothing, and a query naming a customer beside words common in notes
// lost the customer's row and said the name was in nothing ("Tidebrook
// Parcel overdue invoices").
//
// A row's word is weighed by its rarity in everything find reads, rows
// and items together: in a workspace of a few hundred thousand rows that
// is its rarity among rows, and in a small one a table of twenty rows
// does not make every word in it seem common.
func (s *searcher) weighRows(ms []match) {
	limit := rowCommonAt(s.rowsHeld)
	for i := range ms {
		m := &ms[i]
		if m.rowsDF > 0 {
			m.rowIDF = idf(int(s.rowsHeld)+s.indexSize, int(m.rowsDF)+m.df)
		}
		if m.rowsMore || m.rowsDF > limit {
			m.rowCommon = true
			m.rowIDF *= commonWeight
		}
	}
}

// rowsOnly says whether a rare term of the query is held by rows and by
// no item: the rows then answer, and an item holding only common words is
// no hit, as it is beside any rare word.
func rowsOnly(ms []match) bool {
	for _, m := range ms {
		if m.df == 0 && m.rowRare() {
			return true
		}
	}
	return false
}

// narrow weighs each term and reads which items hold it, as far as they
// can be hits: every item holding a rare term, and of the items holding a
// common one only those that also hold a rare one. When every term is
// common, the hits are the items holding all of them, or, when none does,
// those holding the rarest.
func (s *searcher) narrow(ctx context.Context, ms []match) error {
	if !s.r.inItems() || len(ms) == 0 {
		return nil
	}
	n := s.indexSize
	limit := commonAt(n)
	var rare []int
	for i := range ms {
		m := &ms[i]
		m.idf = idf(n, m.df)
		if m.df > limit && !m.partial {
			m.common = true
			m.idf *= commonWeight
		} else if m.df > 0 {
			rare = append(rare, i)
		}
	}
	conn := s.tx.Conn
	cols := s.r.columns()
	within := "" // the FTS5 expression every hit holds, when there is one
	if len(rare) == 0 && rowsOnly(ms) {
		s.within = ""
		return nil
	}
	if len(rare) == 0 {
		all := termExprs(ms)
		if len(all) > 1 {
			and := search.In(cols, search.And(all))
			if k, err := store.CountItems(ctx, conn, and); err != nil {
				return err
			} else if k > 0 {
				within = search.And(all)
			}
		}
		if within == "" {
			rarest := -1
			for i, m := range ms {
				if m.df > 0 && (rarest < 0 || m.df < ms[rarest].df) {
					rarest = i
				}
			}
			if rarest < 0 {
				return nil
			}
			ms[rarest].common = false
			ms[rarest].idf = idf(n, ms[rarest].df)
			rare = []int{rarest}
		}
	}
	if within == "" {
		var exprs []string
		for _, i := range rare {
			if !ms[i].partial {
				exprs = append(exprs, ms[i].term.Expr())
			}
		}
		within = search.Or(exprs)
	}
	s.within = within
	s.scoped = s.r.filtered() && len(rare) > 0 && anyCommon(ms)
	candidates := map[int64]bool{}
	for _, i := range rare {
		if ms[i].partial {
			for id := range ms[i].items {
				candidates[id] = true
			}
		}
	}
	for i := range ms {
		m := &ms[i]
		if m.partial || m.df == 0 {
			continue
		}
		expr := m.term.Expr()
		limited := func(e string) string {
			if within == "" || (!m.common && len(rare) > 0) || s.scoped {
				return e
			}
			return search.And([]string{e, "(" + within + ")"})
		}
		var err error
		if m.items, err = store.MatchItemIDs(ctx, conn, search.In(cols, limited(expr)), false); err != nil {
			return err
		}
		if tcols := titleColumns(cols); len(tcols) > 0 {
			if m.titles, err = store.MatchItemIDs(ctx, conn, search.In(tcols, limited(expr)), false); err != nil {
				return err
			}
			keepIn(m.titles, m.items)
		}
		if len(m.term.Forms) > 1 || len(m.term.Also) > 0 {
			if m.exact, err = store.MatchItemIDs(ctx, conn, search.In(cols, limited(m.term.ExactExpr())), false); err != nil {
				return err
			}
			keepIn(m.exact, m.items)
		}
		if !m.common {
			for id := range m.items {
				candidates[id] = true
			}
		}
	}
	// A common term read in full (only partial terms were rare) holds
	// items no rare term does.
	for i := range ms {
		if ms[i].common && within == "" && !s.scoped {
			keepIn(ms[i].items, candidates)
			keepIn(ms[i].titles, candidates)
		}
	}
	return nil
}

// titleColumns is the columns of a name, title and extra that in= allows.
func titleColumns(cols []string) []string {
	all := []string{store.ColName, store.ColTitle, store.ColExtra}
	if len(cols) == 0 {
		return all
	}
	var out []string
	for _, c := range all {
		if contains(cols, c) {
			out = append(out, c)
		}
	}
	if len(out) == 0 {
		return nil // in=body: no title match counts double
	}
	return out
}

func keepIn(set, in map[int64]bool) {
	for id := range set {
		if !in[id] {
			delete(set, id)
		}
	}
}

// fill reads the full sets of terms that only filter (any=), unnarrowed.
func (s *searcher) fill(ctx context.Context, ms []match) error {
	for i := range ms {
		m := &ms[i]
		if m.partial || m.df == 0 {
			continue
		}
		var err error
		if m.items, err = store.MatchItemIDs(ctx, s.tx.Conn, search.In(s.r.columns(), m.term.Expr()), false); err != nil {
			return err
		}
	}
	return nil
}

// rank is how well an item answers: the rarity of each term it holds, by
// how it matched and where, lowered for stale material.
func (s *searcher) rank(ms []match, h *hit) float64 {
	total := 0.0
	for i, m := range ms {
		if h.mask&(1<<i) == 0 {
			continue
		}
		w := m.idf * m.quality(h.e.ID)
		switch {
		case h.rows != nil && h.rows.named&(1<<i) == 0:
			w = m.rowIDF * m.rowQuality()
		case h.rows != nil:
			// Matched by the table's name or columns: an item's word.
		case m.titles[h.e.ID]:
			w *= weightTitle
		}
		total += w
	}
	for i, m := range ms {
		if h.onAnchor&(1<<i) != 0 {
			total += m.idf * anchorWeight
		}
	}
	return total * h.stale.factor()
}
