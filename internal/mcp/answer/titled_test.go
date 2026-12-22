package answer

import "testing"

// A holder named after its rank is named once: a librarian named
// librarian was called "the librarian, librarian".
func TestTitled(t *testing.T) {
	for _, c := range []struct{ title, name, extra, want string }{
		{"librarian", "keeper", "", "the librarian, keeper,"},
		{"librarian", "librarian", "", "the librarian"},
		{"librarian", "Librarian", "", "the librarian"},
		{"Chief of Staff", "chief-of-staff", "(there is no librarian)", "the Chief of Staff (there is no librarian)"},
		{"Chief of Staff", "helper", "(there is no librarian)", "the Chief of Staff, helper (there is no librarian),"},
	} {
		if got := Titled(c.title, c.name, c.extra); got != c.want {
			t.Errorf("Titled(%q, %q) = %q, want %q", c.title, c.name, got, c.want)
		}
	}
}
