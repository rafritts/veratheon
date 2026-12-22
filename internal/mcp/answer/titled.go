package answer

import "strings"

// Titled is a rank holder named in a sentence: "the librarian, keeper,",
// or just "the librarian" when the holder is named after its rank, so a
// bot never reads "the librarian, librarian,". title is "librarian" or
// "Chief of Staff"; extra, when set, follows the name inside the commas.
func Titled(title, name, extra string) string {
	norm := func(s string) string {
		return strings.ToLower(strings.NewReplacer("-", "", "_", "", " ", "").Replace(s))
	}
	if norm(name) == norm(title) {
		if extra != "" {
			return "the " + title + " " + extra
		}
		return "the " + title
	}
	if extra != "" {
		return "the " + title + ", " + name + " " + extra + ","
	}
	return "the " + title + ", " + name + ","
}
