package find

// A word common across the workspace may be rare within the filters: a
// bot's own "Handoff to …" notes are a few dozen of the thousand notes
// holding "handoff". Judged against the whole workspace, such a word only
// ordered the hits holding the rarer words, and find q="handoff handing
// over" author=@osprey answered with one note that said "by hand". With
// filters, the common words are read in full,
// and one that few items within the filters hold narrows there as a rare
// word does.

// anyCommon says whether a term of the query is too common to narrow.
func anyCommon(ms []match) bool {
	for _, m := range ms {
		if m.common {
			return true
		}
	}
	return false
}

// scopeCommon makes rare each common term that no more of the items the
// filters kept hold than would make it common in the whole index.
func (s *searcher) scopeCommon(ms []match, kept []hit) {
	limit := commonAt(s.indexSize)
	for i := range ms {
		m := &ms[i]
		if !m.common {
			continue
		}
		n := 0
		for _, h := range kept {
			if h.mask&(1<<i) != 0 {
				n++
			}
		}
		if n <= limit {
			m.common = false
			m.idf = idf(s.indexSize, m.df)
		}
	}
}

// withRare is the hits that hold a rare term.
func withRare(ms []match, hits []hit) []hit {
	out := hits[:0]
	for _, h := range hits {
		if holdsRare(ms, h.mask) {
			out = append(out, h)
		}
	}
	return out
}

// byAuthorOnly says whether a listing by author= leaves comments and desk
// requests out: what a bot wrote is its notes and docs first, and its
// comments are many and short: author= with sort=path once answered with
// fifty comments and no notes. kind=comment or
// kind=desk lists them; a q they match finds them.
func (s *searcher) byAuthorOnly() bool {
	return s.authors != nil && len(s.r.kinds) == 0
}
