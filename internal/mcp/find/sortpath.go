package find

import (
	"context"
	"strings"
)

// sort=path lists like a folder: notes, docs and Conventions by path,
// then tables and their rows, pointers, comments by what they are on,
// bots, guests and groups, and desk requests, each by name with numbers
// read as numbers (c9 before c10). sort=-path is the same backwards.
// Before this, a listing by path was one alphabet over every kind, and a
// bot's fifty comments (c10, c102, c110, …) came before its notes.

// pathGroup is where a kind of hit lies in a listing by path.
func pathGroup(h hit) int {
	switch {
	case h.rows != nil, h.kind == kindTable:
		return 1
	case h.kind == kindPointer:
		return 2
	case h.kind == kindComment:
		return 3
	case h.kind == kindBot, h.kind == kindGuest, h.kind == kindGroup:
		return 4
	case h.kind == kindDesk:
		return 5
	}
	return 0
}

// pathKeys is each hit's group and the name it sorts by: a comment by the
// thing it is on, then its own id.
func (s *searcher) pathKeys(ctx context.Context, hits []hit, labels []string) ([]int, []string) {
	groups := make([]int, len(hits))
	keys := make([]string, len(hits))
	for i, h := range hits {
		groups[i], keys[i] = pathGroup(h), labels[i]
		if h.kind == kindComment {
			if t, ok := s.thread(ctx, h.e.Scope); ok {
				keys[i] = t.Anchor + "\x00" + labels[i]
			}
		}
	}
	return groups, keys
}

// naturalLess compares names with each run of digits read as a number.
func naturalLess(a, b string) bool {
	for a != "" && b != "" {
		da, db := digitRun(a), digitRun(b)
		if da > 0 && db > 0 {
			x, y := strings.TrimLeft(a[:da], "0"), strings.TrimLeft(b[:db], "0")
			if len(x) != len(y) {
				return len(x) < len(y)
			}
			if x != y {
				return x < y
			}
			a, b = a[da:], b[db:]
			continue
		}
		if a[0] != b[0] {
			return a[0] < b[0]
		}
		a, b = a[1:], b[1:]
	}
	return len(a) < len(b)
}

func digitRun(s string) int {
	n := 0
	for n < len(s) && s[n] >= '0' && s[n] <= '9' {
		n++
	}
	return n
}
