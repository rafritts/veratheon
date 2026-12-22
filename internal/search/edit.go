package search

import "strings"

// Distance is the number of single-letter edits (insert, delete, change,
// or swap of two neighbours) between a and b, counted up to max: past it
// the answer is max+1.
func Distance(a, b string, max int) int {
	ra, rb := []rune(a), []rune(b)
	if d := len(ra) - len(rb); d > max || -d > max {
		return max + 1
	}
	prev2 := make([]int, len(rb)+1)
	prev := make([]int, len(rb)+1)
	cur := make([]int, len(rb)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(ra); i++ {
		cur[0] = i
		low := cur[0]
		for j := 1; j <= len(rb); j++ {
			cost := 1
			if ra[i-1] == rb[j-1] {
				cost = 0
			}
			v := min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
			if i > 1 && j > 1 && ra[i-1] == rb[j-2] && ra[i-2] == rb[j-1] {
				v = min(v, prev2[j-2]+1)
			}
			cur[j] = v
			low = min(low, v)
		}
		if low > max {
			return max + 1
		}
		prev2, prev, cur = prev, cur, prev2
	}
	return min(prev[len(rb)], max+1)
}

// Reach is how many edits a misspelling of a word this long may hold: none
// under five letters, one up to eight, two from nine. A word
// with a digit in it is never corrected: 2045 is not a misspelt 204, and
// reading it so would answer a question about a ticket that does not exist.
func Reach(w string) int {
	if strings.ContainsAny(w, "0123456789") {
		return 0
	}
	switch n := len([]rune(w)); {
	case n < 5:
		return 0
	case n <= 8:
		return 1
	}
	return 2
}
