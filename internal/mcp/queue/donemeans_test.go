package queue_test

import (
	"testing"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
)

// The same paragraph on every take went unread. A take
// shows what done means whole on a bot's first take from the queue and
// after it changed; otherwise one line with the call that shows it.
func TestDoneMeansIsShownWholeWhenNewToTheTaker(t *testing.T) {
	s := newScene(t)
	s.line()
	for _, c := range []string{"Hooli", "Initech", "Umbrella", "Globex"} {
		s.must(s.sales, "add", verb.Args{"queue": "research", "payload": c})
	}
	take := func(rq string) string {
		t.Helper()
		return s.must(s.scout, "take", verb.Args{"queue": "research", "request_id": rq}).Render()
	}
	first := take("a")
	has(t, first, "done means (queue research):\n    One company. Done means a summary note under general/research/.")
	s.must(s.scout, "finish", verb.Args{"id": "1", "result": "ok"})
	s.Clock.Advance(14 * time.Minute)
	second := take("b")
	has(t, second, "done means, how to pass on and the lease: unchanged since your take at 09:00 UTC · queue op=read queue=research whole=true shows them")
	hasNot(t, second, "Done means a summary note")
	has(t, s.must(s.writer, "take", verb.Args{"queue": "research", "request_id": "w"}).Render(), "done means (queue research):")

	s.must(s.keeper, "change", verb.Args{"queue": "research", "description": "One company. Done means a summary note and a row in leads."})
	third := take("c")
	has(t, third, "done means (queue research, changed since your take at 09:00 UTC):\n    One company. Done means a summary note and a row in leads.")
	hasNot(t, s.must(s.scout, "read", verb.Args{"id": "4"}).Render(), "done means")
	has(t, s.must(s.sales, "read", verb.Args{"queue": "research"}).Render(), "done means:\n    One company. Done means a summary note and a row in leads.")
}

// A vetter said the whole paragraph came back on every take.
// The second and third takes are one line, and so is the take after a
// retry of the first; the retry itself returns the first take's reply.
func TestDoneMeansIsOneLineOnLaterTakesAndAfterARetry(t *testing.T) {
	s := newScene(t)
	s.line()
	for _, c := range []string{"Hooli", "Initech", "Umbrella", "Globex"} {
		s.must(s.sales, "add", verb.Args{"queue": "research", "payload": c})
	}
	take := func(rq string) string {
		t.Helper()
		return s.must(s.scout, "take", verb.Args{"queue": "research", "request_id": rq}).Render()
	}
	// Said once, with the whole block: a finish is final,
	// and how to tie an issue to an item.
	has(t, take("a"), "done means (queue research):",
		"A finish is final for you; dry_run=true previews one. Could not finish one? issue op=open from=#queues/research/<id> ties an issue to it.")
	retry := take("a")
	// A retry is the first take's reply again, which may have been lost:
	// the whole block with it.
	has(t, retry, "i1 ", "done means (queue research):")
	hasNot(t, retry, "i2 ")
	s.must(s.scout, "finish", verb.Args{"id": "1", "result": "ok"})
	for _, rq := range []string{"b", "c"} {
		later := take(rq)
		has(t, later, "done means, how to pass on and the lease: unchanged since your take at 09:00 UTC")
		hasNot(t, later, "Done means a summary note", "A finish is final")
	}
}
