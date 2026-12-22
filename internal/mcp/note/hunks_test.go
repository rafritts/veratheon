package note

import (
	"reflect"
	"testing"
)

func TestHunks(t *testing.T) {
	cases := []struct {
		name          string
		before, after string
		want          []DiffHunk
	}{
		{"same", "a\nb", "a\nb", nil},
		{"one line changed", "a\nb\nc", "a\nB\nc", []DiffHunk{{
			OldFrom: 1, OldCount: 3, NewFrom: 1, NewCount: 3,
			Lines: []DiffLine{{' ', "a", 1, 1}, {'-', "b", 2, 0}, {'+', "B", 0, 2}, {' ', "c", 3, 3}},
		}}},
		{"added at the end", "a", "a\nb", []DiffHunk{{
			OldFrom: 1, OldCount: 1, NewFrom: 1, NewCount: 2,
			Lines: []DiffLine{{' ', "a", 1, 1}, {'+', "b", 0, 2}},
		}}},
		{"into an empty note", "", "x", []DiffHunk{{
			OldFrom: 1, OldCount: 1, NewFrom: 1, NewCount: 1,
			Lines: []DiffLine{{'-', "", 1, 0}, {'+', "x", 0, 1}},
		}}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := Hunks(c.before, c.after); !reflect.DeepEqual(got, c.want) {
				t.Fatalf("got %+v\nwant %+v", got, c.want)
			}
		})
	}
}

// Far-apart changes are separate hunks with their own line numbers; the
// rendered diff is built from the same hunks.
func TestHunksAreSeparateAndRenderAsUnified(t *testing.T) {
	var a, b []string
	for i := 1; i <= 20; i++ {
		a = append(a, string(rune('a'+i)))
	}
	b = append(b, a...)
	b[1], b[17] = "X", "Y"
	hs := hunksOf(a, b)
	if len(hs) != 2 || hs[0].OldFrom != 1 || hs[1].OldFrom != 15 || hs[1].NewFrom != 15 {
		t.Fatalf("hunks: %+v", hs)
	}
	u := unified(a, b)
	if u[0] != "@@ -1,5 +1,5 @@" || u[len(u)-1] != " "+a[19] {
		t.Fatalf("unified: %q", u)
	}
	if added, removed := LineCounts("a\nb", "a\nc\nd"); added != 2 || removed != 1 {
		t.Fatalf("counts %d %d", added, removed)
	}
}
