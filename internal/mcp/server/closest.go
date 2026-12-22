package server

import (
	"sort"
	"strings"
)

// closest returns up to three of candidates nearest to name: the
// near-misses a bot most likely meant.
func closest(name string, candidates []string) []string {
	type scored struct {
		s string
		d int
	}
	name = strings.ToLower(name)
	limit := max(1, len(name)/3)
	var hits []scored
	for _, c := range candidates {
		lc := strings.ToLower(c)
		d := distance(name, lc)
		if strings.HasPrefix(lc, name) || strings.HasPrefix(name, lc) {
			d = min(d, 1)
		}
		if d <= limit {
			hits = append(hits, scored{c, d})
		}
	}
	sort.SliceStable(hits, func(i, j int) bool { return hits[i].d < hits[j].d })
	out := make([]string, 0, 3)
	for i := 0; i < len(hits) && i < 3; i++ {
		out = append(out, hits[i].s)
	}
	return out
}

// distance is the edit distance with swapped neighbours counting as one
// edit (optimal string alignment), by bytes: names here are ASCII. A swap
// is the commonest slip in a typed name: "breifing", "modle".
func distance(a, b string) int {
	d := make([][]int, len(a)+1)
	for i := range d {
		d[i] = make([]int, len(b)+1)
		d[i][0] = i
	}
	for j := range d[0] {
		d[0][j] = j
	}
	for i := 1; i <= len(a); i++ {
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			d[i][j] = min(d[i-1][j]+1, d[i][j-1]+1, d[i-1][j-1]+cost)
			if i > 1 && j > 1 && a[i-1] == b[j-2] && a[i-2] == b[j-1] {
				d[i][j] = min(d[i][j], d[i-2][j-2]+1)
			}
		}
	}
	return d[len(a)][len(b)]
}
