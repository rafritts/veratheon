package find

import "strings"

// How many hits hold the query's words, for the title and the JSON.

// holdingTitle says how many hits hold all the words. A word that matched
// nothing is held by no hit, so then it says so and counts the hits holding
// the other words instead.
func (res *result) holdingTitle() []string {
	others := res.holdingOthers()
	missing := res.missingWords()
	if len(missing) == 0 {
		if others == 0 {
			return []string{"none holds all the words"}
		}
		return []string{plural(others, "holds all the words", "hold all the words")}
	}
	out := []string{"none holds " + strings.Join(missing, ", ")}
	if others == 0 {
		return append(out, "none holds all the other words")
	}
	return append(out, plural(others, "holds the other words", "hold the other words"))
}

// missingWords is the terms that matched nothing.
func (res *result) missingWords() []string {
	var out []string
	for _, m := range res.matches {
		if m.df == 0 && !m.inRows() {
			out = append(out, m.term.Text)
		}
	}
	return out
}

// wordsUsed is how many terms matched anything.
func (res *result) wordsUsed() int {
	n := 0
	for _, m := range res.matches {
		if m.df > 0 || m.inRows() {
			n++
		}
	}
	return n
}

// holdingAll is how many hits hold every term: none when a term matched
// nothing.
func (res *result) holdingAll() int {
	if len(res.missingWords()) > 0 {
		return 0
	}
	return res.holdingOthers()
}

// holdingOthers is how many hits hold every term that matched anything.
func (res *result) holdingOthers() int {
	var want uint32
	for i, m := range res.matches {
		if m.df > 0 || m.inRows() {
			want |= 1 << i
		}
	}
	n := 0
	for _, h := range res.hits {
		if h.mask&want == want {
			n++
		}
	}
	return n
}

// holding is how many hits hold term i: an item holding it, or a table
// whose rows do.
func (res *result) holding(i int) int {
	n := 0
	for _, h := range res.hits {
		if h.foundMask()&(1<<i) != 0 {
			n++
		}
	}
	return n
}
