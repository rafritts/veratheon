// Package guide holds the documents Veratheon teaches Tyrant with, embedded in
// the binary: the server instructions, the Tyrant workspace guide, and the
// chapters asked for by topic.
package guide

import (
	"embed"
	"strings"
)

//go:embed *.md
var files embed.FS

func read(name string) string {
	b, err := files.ReadFile(name)
	if err != nil {
		panic("guide: missing embedded " + name)
	}
	return strings.TrimSpace(string(b))
}

// Instructions is the MCP server's instructions field.
func Instructions() string { return read("instructions.md") }

// Doc is one guide.
type Doc struct {
	Name string
	Text string
}

// Main returns the single workspace guide for Tyrant.
func Main() Doc { return Doc{Name: "tyrant", Text: read("tyrant.md")} }

// All returns the main guide.
func All() []Doc { return []Doc{Main()} }

// Topics are the guide's chapters asked for with enter op=guide topic=<name>.
func Topics() []Doc {
	return []Doc{
		{"moving-in", read("moving-in.md")},
		{"settings", read("settings.md")},
		{"issues", read("issues.md")},
		{"work", read("work.md")},
		{"limits", Limits()},
	}
}

// Topic returns one chapter by name.
func Topic(name string) (Doc, bool) {
	for _, d := range Topics() {
		if d.Name == name {
			return d, true
		}
	}
	return Doc{}, false
}

// TopicNames is the chapters' names, for help and refusals.
func TopicNames() []string {
	var out []string
	for _, d := range Topics() {
		out = append(out, d.Name)
	}
	return out
}
