package library

import (
	"fmt"
	"strings"
)

// capList joins up to MaxList names and counts the rest: "a, b and 3 more".
func capList(names []string) string {
	if len(names) <= MaxList {
		return strings.Join(names, ", ")
	}
	return strings.Join(names[:MaxList], ", ") + fmt.Sprintf(" and %d more", len(names)-MaxList)
}

func orNone(s string) string {
	if s == "" {
		return "none"
	}
	return s
}
