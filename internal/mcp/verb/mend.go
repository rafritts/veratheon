package verb

import "strings"

// Hyphenate is s as a name of lower case letters, digits and sep: lower
// cased, every run of other characters one sep, none at either end, cut to
// max bytes. "" when nothing is left.
func Hyphenate(s string, sep byte, max int) string {
	var b strings.Builder
	gap := false
	for _, r := range strings.ToLower(strings.TrimSpace(s)) {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
			if gap && b.Len() > 0 {
				b.WriteByte(sep)
			}
			gap = false
			b.WriteRune(r)
			continue
		}
		gap = true
	}
	out := b.String()
	if len(out) > max {
		out = strings.TrimRight(out[:max], string(sep))
	}
	return out
}

// MendName mends a string value with Hyphenate; ok is false when the value
// is not a string, nothing is left, or nothing changed.
func MendName(sep byte, max int) func(any) (string, bool) {
	return func(v any) (string, bool) {
		s, isString := v.(string)
		if !isString {
			return "", false
		}
		m := Hyphenate(s, sep, max)
		return m, m != "" && m != s
	}
}
