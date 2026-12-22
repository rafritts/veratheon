package watch

import (
	"fmt"
	"strconv"
	"strings"
)

// num writes a whole number with thousands separators: 12,345.
func num(n int64) string {
	s := strconv.FormatInt(n, 10)
	neg := strings.HasPrefix(s, "-")
	s = strings.TrimPrefix(s, "-")
	var b strings.Builder
	for i, r := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(r)
	}
	if neg {
		return "-" + b.String()
	}
	return b.String()
}

// count is "1 call" or "12,345 calls". Words ending in y take "ies".
func count(n int64, word string) string {
	if n == 1 {
		return "1 " + word
	}
	if strings.HasSuffix(word, "y") && !strings.HasSuffix(word, "ay") {
		return num(n) + " " + word[:len(word)-1] + "ies"
	}
	if strings.HasSuffix(word, "s") {
		return num(n) + " " + word + "es"
	}
	return num(n) + " " + word + "s"
}

// size is an exact byte count: "48,213 bytes".
func size(n int64) string { return count(n, "byte") }

// ofTotal is the "N of M" every capped list states.
func ofTotal(shown, total int) string { return fmt.Sprintf("%d of %d", shown, total) }

// capJoin joins up to n items and counts the rest: "a, b and 3 more".
func capJoin(items []string, n int) string {
	if len(items) <= n {
		return strings.Join(items, ", ")
	}
	return strings.Join(items[:n], ", ") + fmt.Sprintf(" and %d more", len(items)-n)
}

// orNone is s, or "none" when it is empty.
func orNone(s string) string {
	if s == "" {
		return "none"
	}
	return s
}

// ms is a duration in milliseconds as the trail records it.
func ms(n int64) string { return num(n) + " ms" }
