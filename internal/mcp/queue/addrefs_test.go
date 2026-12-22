package queue_test

import (
	"testing"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
)

// A batch add's receipt reported the references of its last
// item only, so an adder of 13 could not tell whether the other 12 were
// checked, and a reference in an earlier item that names nothing went
// unsaid.
func TestABatchAddReceiptSpeaksForEveryItemsReferences(t *testing.T) {
	s := newScene(t)
	s.line()
	all := s.must(s.sales, "add", verb.Args{"queue": "research", "items": []any{
		map[string]any{"payload": "ask @scout about Hooli"},
		map[string]any{"payload": "ask @writer about Initech"},
		map[string]any{"payload": "Umbrella, nobody to ask"},
	}}).Render()
	has(t, all, "references: 2 found across 2 items")
	hasNot(t, all, "@writer found")

	mixed := s.must(s.sales, "add", verb.Args{"queue": "research", "items": []any{
		map[string]any{"payload": "see #general/no-such-note for Globex"},
		map[string]any{"payload": "ask @scout about Acme"},
	}}).Render()
	has(t, mixed, "1 found across 1 item · ", "#general/no-such-note", "not found", "(i4)")

	// One item keeps its own finding, as before.
	one := s.must(s.sales, "add", verb.Args{"queue": "research", "payload": "ask @scout about Stark"}).Render()
	has(t, one, "references: @scout found")
}
