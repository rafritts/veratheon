package refs

import (
	"sort"
	"strings"
)

// Nearest returns up to n candidates close to name, closest first and then
// by name, so the same question always gets the same answer. A candidate
// qualifies when its edit distance is small for its length, or when it
// shares name's last path segment ("finance/q3" for "reports/q3").
func Nearest(name string, candidates []string, n int) []string {
	type scored struct {
		s string
		d int
	}
	limit := max(2, len([]rune(name))/3)
	base := lastSegment(name)
	var hits []scored
	for _, c := range candidates {
		if c == name {
			continue
		}
		d := distance(strings.ToLower(name), strings.ToLower(c))
		if d > limit && !(base != "" && strings.EqualFold(lastSegment(c), base)) {
			continue
		}
		hits = append(hits, scored{c, d})
	}
	sort.Slice(hits, func(i, j int) bool {
		if hits[i].d != hits[j].d {
			return hits[i].d < hits[j].d
		}
		return hits[i].s < hits[j].s
	})
	var out []string
	for i := 0; i < len(hits) && i < n; i++ {
		out = append(out, hits[i].s)
	}
	return out
}

func lastSegment(p string) string {
	p = strings.TrimSuffix(p, "/")
	return p[strings.LastIndex(p, "/")+1:]
}

// distance is the Levenshtein distance between a and b, over runes. Names
// are short; very long ones are compared on their first 200 runes.
func distance(a, b string) int {
	ra, rb := []rune(a), []rune(b)
	if len(ra) > 200 {
		ra = ra[:200]
	}
	if len(rb) > 200 {
		rb = rb[:200]
	}
	prev := make([]int, len(rb)+1)
	cur := make([]int, len(rb)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(ra); i++ {
		cur[0] = i
		for j := 1; j <= len(rb); j++ {
			cost := 1
			if ra[i-1] == rb[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
		}
		prev, cur = cur, prev
	}
	return prev[len(rb)]
}
