package note

import "slices"

// collision is one passage both writers changed differently.
type collision struct {
	BaseFrom, BaseTo int      // lines of the base version, 0-based, end exclusive
	Theirs, Mine     []string // what each made of that passage
}

// merge3 carries mine (a change made against base) across theirs (what the
// note became meanwhile). Changes to separate passages are both kept.
// Changes that overlap or touch are a collision unless they are identical:
// treating neighbouring lines as colliding refuses a little more often than
// it must, and never joins two edits that only made sense apart.
func merge3(base, theirs, mine []string) ([]string, []collision) {
	type side struct {
		h    hunk
		mine bool
	}
	var all []side
	for _, h := range diff(base, theirs) {
		all = append(all, side{h, false})
	}
	for _, h := range diff(base, mine) {
		all = append(all, side{h, true})
	}
	slices.SortStableFunc(all, func(x, y side) int { return x.h.AFrom - y.h.AFrom })

	var out []string
	var hits []collision
	pos := 0
	for k := 0; k < len(all); {
		lo, hi := all[k].h.AFrom, all[k].h.ATo
		end := k + 1
		for end < len(all) && all[end].h.AFrom <= hi {
			hi = max(hi, all[end].h.ATo)
			end++
		}
		cluster := all[k:end]
		k = end

		var t, m []hunk
		for _, s := range cluster {
			if s.mine {
				m = append(m, s.h)
			} else {
				t = append(t, s.h)
			}
		}
		out = append(out, base[pos:lo]...)
		pos = hi
		tr := apply(base, lo, hi, t, theirs)
		mr := apply(base, lo, hi, m, mine)
		switch {
		case len(m) == 0:
			out = append(out, tr...)
		case len(t) == 0, slices.Equal(tr, mr):
			out = append(out, mr...)
		default:
			hits = append(hits, collision{BaseFrom: lo, BaseTo: hi, Theirs: tr, Mine: mr})
			out = append(out, tr...)
		}
	}
	out = append(out, base[pos:]...)
	return out, hits
}

// apply returns what base[lo:hi] becomes under one side's hunks, all of
// which lie inside it.
func apply(base []string, lo, hi int, hs []hunk, to []string) []string {
	var out []string
	p := lo
	for _, h := range hs {
		out = append(out, base[p:h.AFrom]...)
		out = append(out, to[h.BFrom:h.BTo]...)
		p = h.ATo
	}
	return append(out, base[p:hi]...)
}
