package note

import (
	"sort"
	"strings"
)

// nearestLines returns the line numbers (1-based) of up to n lines most
// like target, best first, ties by position. Lines with nothing in common
// are not offered.
func nearestLines(lines []string, target string, n int) []int {
	want := bigrams(target)
	if len(want) == 0 {
		return nil
	}
	type scored struct {
		line  int
		score float64
	}
	var hits []scored
	for i, l := range lines {
		if s := dice(want, bigrams(l)); s > 0.3 {
			hits = append(hits, scored{i + 1, s})
		}
	}
	sort.SliceStable(hits, func(i, j int) bool { return hits[i].score > hits[j].score })
	var out []int
	for i := 0; i < len(hits) && i < n; i++ {
		out = append(out, hits[i].line)
	}
	return out
}

func bigrams(s string) map[string]int {
	r := []rune(strings.ToLower(strings.Join(strings.Fields(s), " ")))
	if len(r) > 400 {
		r = r[:400]
	}
	m := map[string]int{}
	for i := 0; i+1 < len(r); i++ {
		m[string(r[i:i+2])]++
	}
	return m
}

// dice is the Sørensen–Dice similarity of two bigram multisets.
func dice(a, b map[string]int) float64 {
	na, nb, both := 0, 0, 0
	for k, v := range a {
		na += v
		both += min(v, b[k])
	}
	for _, v := range b {
		nb += v
	}
	if na+nb == 0 {
		return 0
	}
	return 2 * float64(both) / float64(na+nb)
}
