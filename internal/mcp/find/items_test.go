package find

import (
	"testing"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/library"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/queue"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
)

// Queue items are found by whoever may read their queue; another bot
// counts them hidden; a visitor never sees them, nor that there are any.
func TestFindQueueItems(t *testing.T) {
	s := newScene(t)
	s.public()
	if a := s.Do(s.A, s.librarian, queue.Verb, "create", verb.Args{"name": "vetting", "takers": []any{"@finance-bot"}}); a.Refused() {
		t.Fatal(a.Render())
	}
	lib := library.New(library.Config{})
	if a := s.Do(s.A, s.librarian, lib, "revoke", verb.Args{"who": "@everyone", "level": "read", "on": "queues/vetting/"}); a.Refused() {
		t.Fatal(a.Render())
	}
	if a := s.Do(s.A, s.finance, queue.Verb, "add", verb.Args{"queue": "vetting", "payload": "Check the ospreyline invoice", "title": "Ospreyline"}); a.Refused() {
		t.Fatal(a.Render())
	}
	text := s.find(s.finance, verb.Args{"q": "ospreyline"}).Render()
	has(t, text, `#queues/vetting/1 · item in queue vetting "Ospreyline"`, "queue op=read id=1")
	has(t, s.find(s.finance, verb.Args{"q": "ospreyline", "kind": "item"}).Render(), "#queues/vetting/1")
	hasNot(t, s.find(s.finance, verb.Args{"q": "ospreyline", "kind": "note"}).Render(), "#queues/vetting/1")

	other := s.find(s.sales, verb.Args{"q": "ospreyline"}).Render()
	hasNot(t, other, "#queues/vetting/1")
	has(t, other, "hidden: 1 you hold no Grant")

	v := s.find(visitor, verb.Args{"q": "ospreyline"}).Render()
	hasNot(t, v, "#queues", "queue item", "hidden:")
}
