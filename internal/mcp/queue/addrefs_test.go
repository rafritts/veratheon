package queue_test

import (
	"testing"

	"github.com/rafritts/veratheon/internal/mcp/verb"
)

// A batch add's receipt speaks for every item's references.
func TestABatchAddReceiptSpeaksForEveryItemsReferences(t *testing.T) {
	s := newScene(t)
	s.line()
	all := s.must(s.human, "add", verb.Args{"queue": "research", "items": []any{
		map[string]any{"payload": "ask @tyrant about Hooli"},
		map[string]any{"payload": "ask @human about Initech"},
		map[string]any{"payload": "Umbrella, nobody to ask"},
	}}).Render()
	has(t, all, "references: 2 found across 2 items")
	hasNot(t, all, "@human found")

	mixed := s.must(s.human, "add", verb.Args{"queue": "research", "items": []any{
		map[string]any{"payload": "see #general/no-such-note for Globex"},
		map[string]any{"payload": "ask @tyrant about Acme"},
	}}).Render()
	has(t, mixed, "1 found across 1 item · ", "#general/no-such-note", "not found", "(i4)")

	// One item keeps its own finding, as before.
	one := s.must(s.human, "add", verb.Args{"queue": "research", "payload": "ask @tyrant about Stark"}).Render()
	has(t, one, "references: @tyrant found")
}
