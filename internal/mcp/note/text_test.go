package note

import (
	"math/rand"
	"reflect"
	"strings"
	"testing"
)

func TestMerge3(t *testing.T) {
	base := "a\nb\nc\nd\ne\n"
	cases := []struct {
		name, theirs, mine, want string
		collides                 bool
	}{
		{"separate lines", "A\nb\nc\nd\ne\n", "a\nb\nc\nd\nE\n", "A\nb\nc\nd\nE\n", false},
		{"same change twice", "a\nB\nc\nd\ne\n", "a\nB\nc\nd\ne\n", "a\nB\nc\nd\ne\n", false},
		{"only mine", base, "a\nb\nX\nd\ne\n", "a\nb\nX\nd\ne\n", false},
		{"only theirs", "a\nb\nX\nd\ne\n", base, "a\nb\nX\nd\ne\n", false},
		{"insert and edit apart", "a\nnew\nb\nc\nd\ne\n", "a\nb\nc\nd\nE\n", "a\nnew\nb\nc\nd\nE\n", false},
		{"same line differently", "a\nb\nX\nd\ne\n", "a\nb\nY\nd\ne\n", "", true},
		{"neighbouring lines collide", "a\nB\nc\nd\ne\n", "a\nb\nC\nd\ne\n", "", true},
		{"both insert at one place", "a\nb\nx\nc\nd\ne\n", "a\nb\ny\nc\nd\ne\n", "", true},
		{"delete against edit", "a\nb\nd\ne\n", "a\nb\nC\nd\ne\n", "", true},
		{"both append at the end", base + "x\n", base + "y\n", "", true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, hits := merge3(rawLines(base), rawLines(c.theirs), rawLines(c.mine))
			if (len(hits) > 0) != c.collides {
				t.Fatalf("collisions: %+v", hits)
			}
			if !c.collides && strings.Join(got, "\n") != c.want {
				t.Fatalf("got %q", strings.Join(got, "\n"))
			}
		})
	}
}

// Diff is checked against its definition: applying its hunks to a gives b.
func TestDiffRebuildsTheNewText(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	words := []string{"a", "b", "c", "d", ""}
	gen := func() []string {
		out := make([]string, rng.Intn(12))
		for i := range out {
			out[i] = words[rng.Intn(len(words))]
		}
		return out
	}
	for range 2000 {
		a, b := gen(), gen()
		hs := diff(a, b)
		var got []string
		p := 0
		for _, h := range hs {
			if h.AFrom < p {
				t.Fatalf("hunks out of order: %+v", hs)
			}
			got = append(got, a[p:h.AFrom]...)
			got = append(got, b[h.BFrom:h.BTo]...)
			p = h.ATo
		}
		got = append(got, a[p:]...)
		if !reflect.DeepEqual(nilIfEmpty(got), nilIfEmpty(b)) {
			t.Fatalf("a=%q b=%q hunks=%+v got=%q", a, b, hs, got)
		}
	}
	if a, r := lineCounts("x\ny\n", "x\nz\nw\n"); a != 2 || r != 1 {
		t.Fatalf("added %d removed %d", a, r)
	}
}

func nilIfEmpty(s []string) []string {
	if len(s) == 0 {
		return nil
	}
	return s
}
