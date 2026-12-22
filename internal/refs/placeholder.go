package refs

import "strings"

// Placeholder reports whether a reference, as written, is template text
// rather than a name: exactly #id, #n (either case) or #<…>. A Chief of
// Staff writing "name the row as #id" in a Convention was
// told twice that #id was not found. A placeholder that does name
// something still resolves; only one that names nothing goes unreported.
func Placeholder(written string) bool {
	name, ok := strings.CutPrefix(written, "#")
	if !ok {
		return false
	}
	return strings.EqualFold(name, "id") || strings.EqualFold(name, "n") ||
		len(name) > 2 && name[0] == '<' && name[len(name)-1] == '>'
}
