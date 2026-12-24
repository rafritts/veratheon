package watch_test

import (
	"strings"
	"testing"

	"github.com/rafritts/veratheon/internal/mcp/queue"
	"github.com/rafritts/veratheon/internal/mcp/verb"
)

// A stuck pile and a paused queue with work waiting are among what
// overview surfaces first.
func TestOverviewNamesStuckAndPausedQueues(t *testing.T) {
	s := newWorld(t)
	s.must(s.human, queue.Verb, "create", verb.Args{"name": "research"})
	s.must(s.tyrant, queue.Verb, "add", verb.Args{"queue": "research", "items": []any{map[string]any{"payload": "a"}, map[string]any{"payload": "b"}}})
	s.must(s.tyrant, queue.Verb, "take", verb.Args{"queue": "research", "request_id": "t"})
	s.must(s.tyrant, queue.Verb, "fail", verb.Args{"id": "1", "reason": "no such company", "retry": false})
	s.must(s.human, queue.Verb, "change", verb.Args{"queue": "research", "paused": true, "note": "budget"})
	if d := s.must(s.tyrant, s.watch, "digest", nil).Render(); !strings.Contains(d, "queues: research 2 added, 0 finished, 1 stuck · queue op=list") {
		t.Errorf("digest:\n%s", d)
	}
	got := s.must(s.tyrant, s.watch, "overview", nil).Render()
	for _, w := range []string{"1 queue item on stuck piles: research 1 · queue op=read queue=research state=stuck",
		"queue research paused just now by human, 1 item waiting"} {
		if !strings.Contains(got, w) {
			t.Errorf("missing %q in:\n%s", w, got)
		}
	}
}
