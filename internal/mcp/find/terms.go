package find

import (
	"context"
	"sort"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/limits"
	"github.com/rafritts/veratheon-tyrant/internal/search"
	"github.com/rafritts/veratheon-tyrant/internal/store"
)

// maxVocabScan is the most index words read when looking for a near
// spelling of one word: those of the same first letter.
const maxVocabScan = 20000

// match is what one term of the query matched.
type match struct {
	term search.Term
	df   int // items holding it where in= looks, readable or not
	// rowsDF is how many indexed rows hold it, readable or not, when rows
	// are searched: a floor when rowsMore. rowTables is how many in each
	// table, complete unless rowsMore.
	rowsDF    int64
	rowsMore  bool
	rowTables map[int64]int64
	// common is set when so many items hold the term that it cannot
	// narrow a search: it ranks for little and adds nothing to the count.
	// rowCommon is the same of rows: too many hold it for it to pick the
	// rows that are hits.
	common    bool
	rowCommon bool
	idf       float64        // rarity among items
	rowIDF    float64        // rarity among rows
	items     map[int64]bool // the candidates holding it
	titles    map[int64]bool // of those, the ones holding it in their name, title or extra
	exact     map[int64]bool // of those, the ones holding it as written; nil when it has no other form
	// partial is set when the term matched nothing as a word and was found
	// as part of a name instead; fixed when it was a misspelling.
	partial bool
	fixed   string // the bot's word, when term is a correction
}

// Match quality: how much a term counts in a hit's score by how it
// matched. The word as written, then its inflections, then the start of a
// word the bot wrote with *, then part of a name, then a misspelling.
const (
	qualityExact   = 1.0
	qualityForm    = 0.85
	qualityPrefix  = 0.8
	qualityPartial = 0.6
	qualityFixed   = 0.5
)

// matchTerms runs each term against the whole index. A term that matches
// nothing as a word is read as the start of a word when it looks like an
// identifier's (search.IDStart), then looked for as part of a name (a partial path or
// number, ≥3 characters), and then as a misspelling of a word the index
// holds; what was done is reported with the answer. Which items each term
// holds is filled in by narrow.
func (s *searcher) matchTerms(ctx context.Context, terms []search.Term) ([]match, error) {
	out := make([]match, len(terms))
	for i, t := range terms {
		m, err := s.matchTerm(ctx, t)
		if err != nil {
			return nil, err
		}
		if m.df == 0 && m.rowsDF == 0 && !t.Phrase() && !t.Exact && !t.Prefix && search.IDStart(t.Words[0]) {
			bt := t
			bt.Prefix, bt.Begun, bt.Forms = true, true, nil
			bm, err := s.matchTerm(ctx, bt)
			if err != nil {
				return nil, err
			}
			if bm.df > 0 || bm.rowsDF > 0 {
				m = bm
			}
		}
		if m.df == 0 && m.rowsDF == 0 {
			if p, err := s.partialName(ctx, t); err != nil {
				return nil, err
			} else if len(p) > 0 {
				m.items, m.titles, m.partial, m.df = p, p, true, len(p)
			} else if fix, ok, err := s.nearSpelling(ctx, t); err != nil {
				return nil, err
			} else if ok {
				ft := t
				ft.Words, ft.Fixed, ft.Exact, ft.Forms = []string{fix}, t.Text, false, nil
				if ft, err = s.inflectOne(ctx, ft); err != nil {
					return nil, err
				}
				if m, err = s.matchTerm(ctx, ft); err != nil {
					return nil, err
				}
				m.fixed = t.Text
			}
		}
		out[i] = m
	}
	return out, nil
}

// matchTerm counts the items a term matches and says whether any row does.
func (s *searcher) matchTerm(ctx context.Context, t search.Term) (match, error) {
	m := match{term: t}
	conn := s.tx.Conn
	expr := t.Expr()
	var err error
	if s.r.inItems() {
		if m.df, err = store.CountItems(ctx, conn, search.In(s.r.columns(), expr)); err != nil {
			return m, err
		}
	}
	if s.rowsAsked() {
		counts, more, err := store.MatchRowsByTable(ctx, conn, expr, limits.SearchRowsCounted)
		if err != nil {
			return m, err
		}
		m.rowsMore, m.rowTables = more, make(map[int64]int64, len(counts))
		for _, c := range counts {
			m.rowsDF += c.N
			m.rowTables[c.TNo] = c.N
		}
	}
	return m, nil
}

// inRows says whether some row holds the term.
func (m match) inRows() bool { return m.rowsDF > 0 }

// itemRare says whether the term picks the items that are hits: some hold
// it, and not so many that it cannot narrow; rowRare the same of rows.
func (m match) itemRare() bool { return m.df > 0 && !m.common }
func (m match) rowRare() bool  { return m.rowsDF > 0 && !m.rowCommon }

// quality is how much the term counts in a hit holding it.
func (m match) quality(id int64) float64 {
	switch {
	case m.partial:
		return qualityPartial
	case m.fixed != "":
		return qualityFixed
	case m.term.Prefix:
		return qualityPrefix
	case m.exact != nil && !m.exact[id]:
		return qualityForm
	}
	return qualityExact
}

// rowQuality is how much the term counts in a row holding it: rows are not
// told apart by which form of a word they hold.
func (m match) rowQuality() float64 {
	switch {
	case m.fixed != "":
		return qualityFixed
	case m.term.Prefix:
		return qualityPrefix
	}
	return qualityExact
}

// partialName is the items whose name, title, sources or old paths hold
// the term's text anywhere, by trigram: "outage-21", "FINAL_v5", "2026-0".
func (s *searcher) partialName(ctx context.Context, t search.Term) (map[int64]bool, error) {
	text := strings.ToLower(strings.TrimSpace(t.Text))
	if len([]rune(text)) < 3 || !s.r.inItems() || (len(s.r.in) > 0 && !contains(s.r.in, "path") && !contains(s.r.in, "title")) {
		return nil, nil
	}
	return store.MatchItemIDs(ctx, s.tx.Conn, `"`+strings.ReplaceAll(text, `"`, `""`)+`"`, true)
}

// nearSpelling is the index word nearest a misspelt one, tried only when
// the word matches nothing at all: five letters or more, within
// search.Reach edits and a quarter of its length, the same first letter,
// held by the most items or rows, and matching something the caller may
// read. A word only a closed area holds is never offered: the correction
// would name what is in it. Another ending of the word, or the word cut
// short or run on ("comet" and "come", "shorten" and "shorter"), is not a
// misspelling of it.
func (s *searcher) nearSpelling(ctx context.Context, t search.Term) (string, bool, error) {
	if t.Phrase() || t.Prefix || t.Exact {
		return "", false, nil
	}
	w := t.Words[0]
	reach := search.Reach(w)
	if reach == 0 || len([]rune(w)) < minFixLen {
		return "", false, nil
	}
	near, err := s.nearVocab(ctx, w, reach)
	if err != nil {
		return "", false, err
	}
	keep := near[:0]
	for _, v := range near {
		if plausibleFix(w, v.Term) {
			keep = append(keep, v)
		}
	}
	sort.SliceStable(keep, func(i, j int) bool {
		di, dj := search.Distance(w, keep[i].Term, reach), search.Distance(w, keep[j].Term, reach)
		if di != dj {
			return di < dj
		}
		return keep[i].Docs > keep[j].Docs
	})
	words, err := s.readableWords(ctx, t, keep, 1)
	if err != nil || len(words) == 0 {
		return "", false, err
	}
	return words[0], true, nil
}

// minFixLen is the shortest word find reads as a misspelling of another.
const minFixLen = 5

// plausibleFix says whether v may be read as a misspelling of w: within a
// quarter of w's length in edits, neither a start of the other, not w with
// another last letter, and not another form of w.
func plausibleFix(w, v string) bool {
	rw, rv := []rune(w), []rune(v)
	reach := search.Reach(w)
	d := search.Distance(w, v, reach)
	if d > reach || float64(d) > float64(len(rw))*0.25 {
		return false
	}
	if strings.HasPrefix(v, w) || strings.HasPrefix(w, v) || search.SameWord(w, v) {
		return false
	}
	if len(rw) == len(rv) && string(rw[:len(rw)-1]) == string(rv[:len(rv)-1]) {
		return false
	}
	return true
}

// nearWords is up to n index words near w, nearest first, for a search
// that found nothing: the workspace's own vocabulary, of what the caller
// may read, by the rules a correction keeps to (plausibleFix).
func (s *searcher) nearWords(ctx context.Context, t search.Term, n int) ([]string, error) {
	w := t.Words[0]
	reach := search.Reach(w)
	if reach == 0 || len([]rune(w)) < minFixLen || t.Prefix || t.Exact {
		return nil, nil
	}
	near, err := s.nearVocab(ctx, w, reach)
	if err != nil {
		return nil, err
	}
	sort.SliceStable(near, func(i, j int) bool {
		return search.Distance(w, near[i].Term, reach) < search.Distance(w, near[j].Term, reach)
	})
	return s.readableWords(ctx, t, near, n)
}

func (s *searcher) nearVocab(ctx context.Context, w string, reach int) ([]store.VocabTerm, error) {
	var all []store.VocabTerm
	for _, vocab := range []string{store.VocabItems, store.VocabRows} {
		near, err := s.vocabNear(ctx, vocab, w, reach)
		if err != nil {
			return nil, err
		}
		all = append(all, near...)
	}
	return all, nil
}

// maxReadableChecks bounds the searches readableWords runs for one word.
const maxReadableChecks = 8

// readableWords is up to n of the candidates, in order, that t does not
// already match and that match something the caller may read.
func (s *searcher) readableWords(ctx context.Context, t search.Term, near []store.VocabTerm, n int) ([]string, error) {
	seen := map[string]bool{}
	var out []string
	checks := 0
	for _, v := range near {
		if len(out) == n || checks == maxReadableChecks {
			break
		}
		if seen[v.Term] || t.Matches(v.Term) || !plausibleFix(t.Words[0], v.Term) {
			continue
		}
		seen[v.Term] = true
		checks++
		ok, err := s.readable(ctx, v.Term)
		if err != nil {
			return nil, err
		}
		if ok {
			out = append(out, v.Term)
		}
	}
	return out, nil
}

// readable says whether a search for the one word w, under the request's
// filters, shows the caller anything.
func (s *searcher) readable(ctx context.Context, w string) (bool, error) {
	terms := search.Parse(w, 1).Terms
	if len(terms) == 0 {
		return false, nil
	}
	ms, err := s.matched(ctx, terms)
	if err != nil {
		return false, err
	}
	items, _, err := s.items(ctx, ms, nil, "")
	if err != nil || len(items) > 0 {
		return len(items) > 0, err
	}
	rows, _, _, err := s.rows(ctx, ms, "")
	return len(rows) > 0, err
}

// begin with its first letter.
func (s *searcher) vocabNear(ctx context.Context, vocab, w string, reach int) ([]store.VocabTerm, error) {
	r := []rune(w)
	from := string(r[0])
	to := string(r[0] + 1)
	terms, err := store.VocabTerms(ctx, s.tx.Conn, vocab, from, to, maxVocabScan)
	if err != nil {
		return nil, err
	}
	var out []store.VocabTerm
	for _, v := range terms {
		if v.Term == w {
			continue
		}
		if n := len([]rune(v.Term)); n-len(r) > reach || len(r)-n > reach {
			continue
		}
		if search.Distance(w, v.Term, reach) <= reach {
			out = append(out, v)
		}
	}
	return out, nil
}
