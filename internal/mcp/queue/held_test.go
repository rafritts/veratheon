package queue_test

import (
	"testing"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
)

// "held by vetter-1 1" read as a typo. queue op=read and
// op=list count what each bot holds in items.
func TestHeldIsCountedInItems(t *testing.T) {
	s := newScene(t)
	s.line()
	for _, p := range []string{"Hooli", "Initech", "Pied Piper"} {
		s.must(s.sales, "add", verb.Args{"queue": "research", "payload": p})
	}
	s.must(s.scout, "take", verb.Args{"queue": "research", "n": 2, "request_id": "a"})
	s.must(s.writer, "take", verb.Args{"queue": "research", "request_id": "b"})
	for _, text := range []string{
		s.must(s.keeper, "read", verb.Args{"queue": "research"}).Render(),
		s.must(s.keeper, "list", verb.Args{}).Render(),
	} {
		has(t, text, "scout holds 2 items (soonest lease until ", "writer holds 1 item (lease until ")
		hasNot(t, text, "held by")
	}
	has(t, s.must(s.writer, "read", verb.Args{"queue": "research"}).Render(), "you hold 1 item (lease until ")
}
