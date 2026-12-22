package answer

import (
	"testing"
	"unicode/utf8"
)

// A table's description was cut mid-word ("their ve…") and a bot could
// not make out the word. A
// cut falls at a word boundary, never longer than n runes, and mid-word
// only when no space lies in the kept half.
func TestClipCutsAtAWord(t *testing.T) {
	desc := "Metro businesses the field-sales team may approach, one row per business. " +
		"phone and email are NULL when we have none. employees is the headcount we last heard. " +
		"notes holds what we know about their vehicles and anything said on earlier calls."
	cases := []struct {
		s    string
		n    int
		want string
	}{
		{desc, 200, "Metro businesses the field-sales team may approach, one row per business. phone and email are NULL when we have none. employees is the headcount we last heard. notes holds what we know about their…"},
		{"short", 10, "short"},
		{"one two three", 8, "one two…"},
		{"one two, three", 10, "one two…"},
		{"abcdefghijkl mn", 8, "abcdefg…"},
		{"ab\ncd ef", 7, "ab cd…"},
	}
	for _, c := range cases {
		got := Clip(c.s, c.n)
		if got != c.want {
			t.Errorf("Clip(%q, %d) = %q, want %q", c.s, c.n, got, c.want)
		}
		if utf8.RuneCountInString(got) > c.n {
			t.Errorf("Clip(%q, %d) is %d runes", c.s, c.n, utf8.RuneCountInString(got))
		}
	}
}
