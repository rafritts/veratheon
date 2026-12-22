package find

import (
	"context"
	"math/bits"
	"sort"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/note"
	"github.com/rafritts/veratheon-tyrant/internal/search"
	"github.com/rafritts/veratheon-tyrant/internal/store"
)

// hit is one line of the answer: an item, or the rows of one table.
type hit struct {
	e       store.SearchEntry
	kind    string // as shown: a note under library/ is a convention
	area    string
	mask    uint32 // the terms matched, by position in the query
	covered int    // how many
	// found is, for rows, every term the table's rows hold, though its best
	// row, which mask is, may not: what the words line counts. 0 for an
	// item, whose mask says it.
	found uint32
	rank  float64 // rarity of the terms held, by how and where; higher is better
	score float64 // bm25; lower is better
	stale staleness
	rows  *rowGroup
	// onAnchor is, for a comment, the terms the path or table its thread
	// is on holds and the comment does not: they rank it at anchorWeight.
	onAnchor uint32
}

// hidden counts matches the caller may not read: by area ("" when in
// none), and by term and area, so a rare word's hidden matches are told
// apart from a long query's sum of common ones.
type hidden struct {
	areas map[string]int
	words map[int]map[string]int
	best  float64 // the best rank a hidden match has
}

func newHidden() hidden { return hidden{areas: map[string]int{}, words: map[int]map[string]int{}} }

func (h hidden) total() int {
	n := 0
	for _, v := range h.areas {
		n += v
	}
	return n
}

// add counts n hidden matches in area holding the terms of mask.
func (h *hidden) add(area string, mask uint32, n int, rank float64) {
	h.areas[area] += n
	for i := 0; mask>>i != 0; i++ {
		if mask&(1<<i) == 0 {
			continue
		}
		if h.words[i] == nil {
			h.words[i] = map[string]int{}
		}
		h.words[i][area] += n
	}
	h.best = max(h.best, rank)
}

// addRows counts n hidden rows of one table in area, by each rare term
// its rows hold.
func (h *hidden) addRows(area string, ms []match, pick []int, tno, n int64, rank float64) {
	h.areas[area] += int(n)
	for _, i := range pick {
		if h.words[i] == nil {
			h.words[i] = map[string]int{}
		}
		k := n
		if c, ok := ms[i].rowTables[tno]; ok {
			k = min(c, n)
		}
		h.words[i][area] += int(k)
	}
	h.best = max(h.best, rank)
}

// foundMask is the terms a hit counts as holding, for the words line.
func (h hit) foundMask() uint32 {
	if h.found != 0 {
		return h.found
	}
	return h.mask
}

func (h *hidden) merge(o hidden) {
	for a, n := range o.areas {
		h.areas[a] += n
	}
	for i, m := range o.words {
		if h.words[i] == nil {
			h.words[i] = map[string]int{}
		}
		for a, n := range m {
			h.words[i][a] += n
		}
	}
	h.best = max(h.best, o.best)
}

// items is every item that matches, filtered by the request and by what
// the caller may read.
func (s *searcher) items(ctx context.Context, ms []match, anyM []match, notExpr string) ([]hit, hidden, error) {
	closed := newHidden()
	if !s.r.inItems() || !s.wantsItems() {
		return nil, closed, nil
	}
	conn := s.tx.Conn
	cover := map[int64]uint32{}
	for i, m := range ms {
		for id := range m.items {
			cover[id] |= 1 << i
		}
	}
	// A hit holds a rare term: an item holding only common ones is not one,
	// unless the filters make one of those rare (scope.go).
	if !s.scoped {
		for id, mask := range cover {
			if !holdsRare(ms, mask) {
				delete(cover, id)
			}
		}
	}
	if len(anyM) > 0 {
		either := map[int64]bool{}
		for _, m := range anyM {
			for id := range m.items {
				either[id] = true
			}
		}
		if len(ms) == 0 {
			for id := range either {
				cover[id] = 0
			}
		}
		for id := range cover {
			if !either[id] {
				delete(cover, id)
			}
		}
	}
	listing := len(ms) == 0 && len(anyM) == 0
	if notExpr != "" {
		out, err := store.MatchItemIDs(ctx, conn, search.In(s.r.columns(), notExpr), false)
		if err != nil {
			return nil, closed, err
		}
		for id := range out {
			delete(cover, id)
		}
	}
	scores := map[int64]float64{}
	if exprs := termExprs(ms); len(exprs) > 0 && len(cover) > 0 && s.r.sort == sortBest {
		expr := search.Or(exprs)
		if s.within != "" && s.within != expr {
			expr = search.And([]string{expr, "(" + s.within + ")"})
		}
		scored, err := store.MatchItems(ctx, conn, search.In(s.r.columns(), expr))
		if err != nil {
			return nil, closed, err
		}
		for _, sc := range scored {
			scores[sc.ID] = sc.Score
		}
	}
	entries, err := s.load(ctx, cover, listing)
	if err != nil {
		return nil, closed, err
	}
	var out, shut []hit
	for _, e := range entries {
		h := hit{e: e, kind: e.Kind, mask: cover[e.ID], covered: bits.OnesCount32(cover[e.ID]), score: scores[e.ID]}
		if e.Kind == kindNote && strings.HasPrefix(e.Name, note.ConventionsFolder) {
			h.kind = kindConvention
		}
		if ok, err := s.keep(ctx, &h); err != nil || !ok {
			if err != nil {
				return nil, closed, err
			}
			continue
		}
		ok, counted, err := s.access(ctx, e, h.area)
		if err != nil {
			return nil, closed, err
		}
		if listing && s.byAuthorOnly() && (h.kind == kindComment || h.kind == kindDesk) {
			if ok {
				s.leftOut++
			}
			continue
		}
		if !ok {
			if counted {
				shut = append(shut, h)
			}
			continue
		}
		if h.kind == kindComment && len(ms) > 0 {
			s.anchorWords(ctx, ms, &h)
		}
		out = append(out, h)
	}
	if s.scoped {
		s.scopeCommon(ms, out)
		out, shut = withRare(ms, out), withRare(ms, shut)
	}
	for i := range out {
		out[i].rank = s.rank(ms, &out[i])
	}
	for i := range shut {
		h := &shut[i]
		closed.add(h.area, rareMask(ms, h.mask), 1, s.rank(ms, h))
	}
	return out, closed, nil
}

// holdsRare says whether a mask holds a term that is not common, or the
// query has no terms.
func holdsRare(ms []match, mask uint32) bool {
	if len(ms) == 0 {
		return true
	}
	for i, m := range ms {
		if mask&(1<<i) != 0 && !m.common {
			return true
		}
	}
	return mask != 0 && allCommon(ms)
}

// allCommon says whether no term of the query is rare: none narrows the
// items, and none is held by rows alone.
func allCommon(ms []match) bool {
	for _, m := range ms {
		if m.itemRare() {
			return false
		}
	}
	return !rowsOnly(ms)
}

// rareMask is the terms of mask that are not common: what hidden counts
// are told by.
func rareMask(ms []match, mask uint32) uint32 {
	for i, m := range ms {
		if m.common {
			mask &^= 1 << i
		}
	}
	return mask
}

// load reads the entries of the candidates, or of every item when the
// request lists without words or the candidates are half the index or
// more.
func (s *searcher) load(ctx context.Context, cover map[int64]uint32, listing bool) ([]store.SearchEntry, error) {
	if !listing && len(cover) < s.indexSize/2 {
		ids := make([]int64, 0, len(cover))
		for id := range cover {
			ids = append(ids, id)
		}
		byID, err := store.SearchEntries(ctx, s.tx.Conn, ids)
		if err != nil {
			return nil, err
		}
		out := make([]store.SearchEntry, 0, len(byID))
		for _, e := range byID {
			out = append(out, e)
		}
		return out, nil
	}
	all, err := store.AllSearchEntries(ctx, s.tx.Conn, "")
	if err != nil || listing {
		return all, err
	}
	out := all[:0]
	for _, e := range all {
		if _, ok := cover[e.ID]; ok {
			out = append(out, e)
		}
	}
	return out, nil
}

// wantsItems says whether the request asks for any kind of item.
func (s *searcher) wantsItems() bool {
	for _, k := range allKinds {
		if k != kindRow && s.r.wants(k) {
			return true
		}
	}
	return false
}

// keep applies the request's filters to an item, and places it.
func (s *searcher) keep(ctx context.Context, h *hit) (bool, error) {
	r, e := s.r, h.e
	switch {
	case len(r.kinds) == 0:
	case h.kind == kindConvention:
		if !r.kinds[kindConvention] && !r.kinds[kindNote] {
			return false, nil
		}
	case h.kind == kindBot:
		want := kindBot
		if p, ok := s.people.ByName(e.Name); ok && p.Kind == store.KindGuest {
			want = kindGuest
		}
		if !r.kinds[want] {
			return false, nil
		}
	case !r.kinds[h.kind]:
		return false, nil
	}
	h.area = s.areaOf(ctx, e)
	if r.area != "" && h.area != r.area {
		return false, nil
	}
	if len(r.under) > 0 || len(r.notUnder) > 0 || r.table != "" {
		path, table := e.Name, ""
		switch e.Kind {
		case kindNote, kindDoc:
		case kindTable:
			path, table = "", e.Name
		case kindComment:
			path, table = s.anchorPath(ctx, e)
		default:
			path = ""
		}
		if len(r.under) > 0 && !underAny(path, r.under) {
			return false, nil
		}
		if path != "" && underAny(path, r.notUnder) {
			return false, nil
		}
		if r.table != "" && table != r.table {
			return false, nil
		}
	}
	if s.authors != nil && !s.authors[e.Who] {
		return false, nil
	}
	if !r.since.IsZero() && e.At.Before(r.since) {
		return false, nil
	}
	if !r.before.IsZero() && !e.At.Before(r.before) {
		return false, nil
	}
	switch r.changed {
	case "yes":
		if e.Version <= 1 {
			return false, nil
		}
	case "no":
		if e.Version > 1 {
			return false, nil
		}
	}
	if !r.versions.holds(e.Version) {
		return false, nil
	}
	if err := s.staleOf(ctx, h); err != nil {
		return false, err
	}
	if r.current && !h.stale.current() {
		return false, nil
	}
	return true, nil
}

func underAny(path string, folders []string) bool {
	for _, f := range folders {
		if strings.HasPrefix(path, f) {
			return true
		}
	}
	return false
}

func termExprs(ms []match) []string {
	var out []string
	for _, m := range ms {
		if !m.partial {
			out = append(out, m.term.Expr())
		}
	}
	return out
}

// order sorts hits: by rank (the rarity of the words each holds, by how
// and where, stale material lowered), then the index's own score, then
// the more recent; or by recent, path or versions as asked.
func (s *searcher) order(ctx context.Context, hits []hit) {
	// Sorted by index, each label made once: a hit is too big to move
	// about, and a search of a common word sorts thousands.
	idx := make([]int, len(hits))
	labels := make([]string, len(hits))
	for i := range hits {
		idx[i], labels[i] = i, label(hits[i])
	}
	var groups []int
	var keys []string
	if s.r.sort == sortPath || s.r.sort == sortPathBack {
		groups, keys = s.pathKeys(ctx, hits, labels)
	}
	sort.SliceStable(idx, func(i, j int) bool {
		x, y := idx[i], idx[j]
		a, b := &hits[x], &hits[y]
		switch s.r.sort {
		case sortPath:
			if groups[x] != groups[y] {
				return groups[x] < groups[y]
			}
			return naturalLess(keys[x], keys[y])
		case sortPathBack:
			if groups[x] != groups[y] {
				return groups[x] < groups[y]
			}
			return naturalLess(keys[y], keys[x])
		case sortRecent:
			if !a.e.At.Equal(b.e.At) {
				return a.e.At.After(b.e.At)
			}
			return labels[x] < labels[y]
		case sortVersions:
			if a.e.Version != b.e.Version {
				return a.e.Version > b.e.Version
			}
			return labels[x] < labels[y]
		}
		if a.rank != b.rank {
			return a.rank > b.rank
		}
		if a.stale.stale() != b.stale.stale() {
			return !a.stale.stale()
		}
		if a.score != b.score {
			return a.score < b.score
		}
		if !a.e.At.Equal(b.e.At) {
			return a.e.At.After(b.e.At)
		}
		return labels[x] < labels[y]
	})
	sorted := make([]hit, len(hits))
	for i, x := range idx {
		sorted[i] = hits[x]
	}
	copy(hits, sorted)
}
