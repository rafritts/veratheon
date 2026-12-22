// Package guide holds the documents Veratheon teaches bots with, embedded in
// the binary: the server instructions, one guide per rank, and the
// chapters any bot can ask for by topic. See
// VERATHEON_APP.md section 10. They are part of the product and versioned
// with the service; a change to one changes how every workspace is run.
package guide

import (
	"embed"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/store"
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

// Instructions is the MCP server's instructions field. It costs context in
// every session, so it stays short.
func Instructions() string { return read("instructions.md") }

// Doc is one guide.
type Doc struct {
	Name string // working-bot, librarian, chief-of-staff
	Text string
}

// All returns every guide, in rank order from the bottom.
func All() []Doc {
	return []Doc{
		{"working-bot", read("working-bot.md")},
		{"librarian", read("librarian.md")},
		{"chief-of-staff", read("chief-of-staff.md")},
	}
}

// Topics are the guide's chapters any bot may ask for by name, with
// enter op=guide topic=<name>: moving in with existing data, the
// workspace's settings (archiving and deletion among them), issues, work
// queues, and
// every limit
// a bot can meet, rendered from internal/limits.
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

// For returns the guide for a rank. A guest reads the working bot's guide,
// which covers guests.
func For(r store.Rank) Doc {
	all := All()
	switch r {
	case store.RankLibrarian:
		return all[1]
	case store.RankChiefOfStaff, store.RankHuman:
		return all[2]
	}
	return all[0]
}
