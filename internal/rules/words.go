package rules

import (
	"strconv"
	"strings"
	"unicode/utf8"
)

func itoa(n int) string { return strconv.Itoa(n) }

func count(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return itoa(n) + " " + word + "s"
}

func pluralS(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}

// verbS is the s of a present-tense verb after a count: "1 reference
// names", "2 references name".
func verbS(n int) string {
	if n == 1 {
		return "s"
	}
	return ""
}

func quote(s string) string { return strconv.Quote(clip(s, 80)) }

func quoteAll(ss []string) string {
	parts := make([]string, len(ss))
	for i, s := range ss {
		parts[i] = quote(s)
	}
	return strings.Join(parts, ", ")
}

func clip(s string, n int) string {
	s = strings.ReplaceAll(s, "\n", " ")
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n-1]) + "…"
}
