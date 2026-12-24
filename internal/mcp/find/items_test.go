package find

import (
	"testing"

	"github.com/rafritts/veratheon/internal/mcp/issue"
	"github.com/rafritts/veratheon/internal/mcp/queue"
	"github.com/rafritts/veratheon/internal/mcp/verb"
)

// Queue items are found by find across both principals, with kind=item
// filtering and queue op=read offered as next.
func TestFindQueueItems(t *testing.T) {
	s := newScene(t)
	if a := s.Do(s.A, s.tyrant, queue.Verb, "create", verb.Args{"name": "vetting"}); a.Refused() {
		t.Fatal(a.Render())
	}
	if a := s.Do(s.A, s.tyrant, queue.Verb, "add", verb.Args{"queue": "vetting", "payload": "Check the ospreyline invoice", "title": "Ospreyline"}); a.Refused() {
		t.Fatal(a.Render())
	}
	for _, cred := range []struct {
		name string
		who  bool
	}{{"tyrant", false}, {"human", true}} {
		c := s.tyrant
		if cred.who {
			c = s.human
		}
		text := s.find(c, verb.Args{"q": "ospreyline"}).Render()
		has(t, text, `#queues/vetting/1 · item in queue vetting "Ospreyline"`, "queue op=read id=1")
		has(t, s.find(c, verb.Args{"q": "ospreyline", "kind": "item"}).Render(), "#queues/vetting/1")
		hasNot(t, s.find(c, verb.Args{"q": "ospreyline", "kind": "note"}).Render(), "#queues/vetting/1")
	}
}

// Issues are found by words in title, body and labels, with kind=issue
// filtering and issue op=read offered as next.
func TestFindIssues(t *testing.T) {
	s := newScene(t)
	if a := s.Do(s.A, s.tyrant, issue.Verb, "open", verb.Args{"title": "Kestrel invoice mismatch", "body": "The kestrel totals are off.", "labels": "billing"}); a.Refused() {
		t.Fatal(a.Render())
	}
	text := s.find(s.human, verb.Args{"q": "kestrel"}).Render()
	has(t, text, `#issues/1 · issue, open "Kestrel invoice mismatch"`, "issue op=read id=1")
	has(t, text, " · changed by tyrant ")
	has(t, s.find(s.human, verb.Args{"q": "zebrafish"}).Render(), "1 issue")
	has(t, s.find(s.human, verb.Args{"q": "kestrel", "kind": "issue"}).Render(), "#issues/1")
	hasNot(t, s.find(s.human, verb.Args{"q": "kestrel", "kind": "note"}).Render(), "#issues/1")
	has(t, s.find(s.human, verb.Args{"q": "billing"}).Render(), "#issues/1")
}
