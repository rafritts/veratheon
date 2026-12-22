package desk

import (
	"fmt"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/store"
)

// line is one request in a list: id, state, age, filer, the ask, and the
// Grant it names.
func line(d store.DeskRequest, filer string, now time.Time) string {
	s := fmt.Sprintf("%-4s %-8s %s by %s: %q", Ref(d.ID), d.State, answer.Ago(now, d.FiledAt), filer, answer.Clip(d.Ask, 90))
	if d.WantLevel != "" {
		s += " · wants " + d.WantLevel + " on " + d.WantOn
	}
	if d.HumanOnly != "" {
		s += " · for the human only"
	}
	if d.Why != "" {
		s += " · why: " + answer.Clip(d.Why, 60)
	}
	if d.State != store.DeskOpen && d.Note != "" {
		s += " · note: " + answer.Clip(d.Note, 60)
	}
	return s
}
