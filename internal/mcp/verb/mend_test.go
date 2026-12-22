package verb

import "testing"

func TestHyphenate(t *testing.T) {
	for _, c := range []struct {
		in, want string
		sep      byte
		max      int
	}{
		{"sales_metro_businesses", "sales-metro-businesses", '-', 40},
		{"  Sales Metro!! ", "sales-metro", '-', 40},
		{"--a__b--", "a-b", '-', 40},
		{"Needs Data", "needs_data", '_', 40},
		{"abcdef-ghij", "abcdef", '-', 7},
		{"!!!", "", '-', 40},
	} {
		if got := Hyphenate(c.in, c.sep, c.max); got != c.want {
			t.Errorf("Hyphenate(%q) = %q, want %q", c.in, got, c.want)
		}
	}
	if _, ok := MendName('-', 40)("sales"); ok {
		t.Error("a valid name is not mended")
	}
	if _, ok := MendName('-', 40)(3.0); ok {
		t.Error("a number is not mended")
	}
}
