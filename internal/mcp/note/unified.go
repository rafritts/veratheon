package note

import "fmt"

// diffContext is how many unchanged lines a unified diff shows around a
// change.
const diffContext = 3

// unified renders the difference between a and b as unified diff lines,
// without the ---/+++ header: "@@ -3,7 +3,8 @@" then " ", "-" and "+"
// lines. Hunks closer than twice the context are joined, as diff -u does.
func unified(a, b []string) []string {
	var out []string
	for _, h := range hunksOf(a, b) {
		out = append(out, fmt.Sprintf("@@ -%d,%d +%d,%d @@", h.OldFrom, h.OldCount, h.NewFrom, h.NewCount))
		for _, l := range h.Lines {
			out = append(out, string(l.Kind)+l.Text)
		}
	}
	return out
}
