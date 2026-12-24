package queue_test

import (
	"testing"

	"github.com/rafritts/veratheon/internal/mcp/verb"
)

// queue op=read and op=list count what each holder holds in items.
func TestHeldIsCountedInItems(t *testing.T) {
	s := newScene(t)
	s.line()
	for _, p := range []string{"Hooli", "Initech", "Pied Piper"} {
		s.must(s.human, "add", verb.Args{"queue": "research", "payload": p})
	}
	s.must(s.tyrant, "take", verb.Args{"queue": "research", "n": 2, "request_id": "a"})
	s.must(s.human, "take", verb.Args{"queue": "research", "request_id": "b"})
	for _, text := range []string{
		s.must(s.human, "read", verb.Args{"queue": "research"}).Render(),
		s.must(s.human, "list", verb.Args{}).Render(),
	} {
		has(t, text, "tyrant holds 2 items (soonest lease until ", "you hold 1 item (lease until ")
		hasNot(t, text, "held by")
	}
	has(t, s.must(s.tyrant, "read", verb.Args{"queue": "research"}).Render(), "you hold 2 items (soonest lease until ", "human holds 1 item (lease until ")
}
