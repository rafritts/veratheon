package answer

import (
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Clip shortens s to at most n runes on one line, marking the cut. It cuts
// at the last space when that keeps at least half: a bot read "what we
// know about their ve…" as a word it could not make out.
func Clip(s string, n int) string {
	s = strings.ReplaceAll(s, "\n", " ")
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)
	keep := r[:n-1]
	if r[n-1] != ' ' {
		for k := len(keep) - 1; k >= len(keep)/2; k-- {
			if keep[k] == ' ' {
				keep = keep[:k]
				break
			}
		}
	}
	return strings.TrimRight(string(keep), " ,;:") + "…"
}

// Pad pads s with spaces to w runes, and always ends it with one space.
func Pad(s string, w int) string {
	if n := utf8.RuneCountInString(s); n < w {
		return s + strings.Repeat(" ", w-n)
	}
	return s + " "
}

// Count is "1 note" or "3 notes".
func Count(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return strconv.Itoa(n) + " " + word + "s"
}

// Size is a byte count for a bot to read: "812 B", "9.1 KB".
func Size(n int) string {
	switch {
	case n < 1024:
		return fmt.Sprintf("%d B", n)
	case n < 1024*1024:
		return fmt.Sprintf("%.1f KB", float64(n)/1024)
	}
	return fmt.Sprintf("%.1f MB", float64(n)/(1024*1024))
}

// Lines is "1 line" or "N lines".
func Lines(n int) string {
	if n == 1 {
		return "1 line"
	}
	return fmt.Sprintf("%d lines", n)
}
