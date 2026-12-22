package queue_test

import (
	"testing"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
)

const pointer = "with wait=50s a take waits up to 50s for an item: queue op=take queue=research wait=50s"

// A bot whose n=3 take got one item, "nothing else waiting",
// never saw an empty take, polled queue op=list by hand and wrote that
// there was no wait option. A take that got fewer than it asked, and a
// list or read showing a taker nothing waiting, now point at wait=.
func TestATakeThatGotFewerThanAskedPointsAtWait(t *testing.T) {
	s := newScene(t)
	s.line()
	s.must(s.sales, "add", verb.Args{"queue": "research", "payload": "Acme"})
	short := s.must(s.scout, "take", verb.Args{"queue": "research", "n": 3, "request_id": "a"}).Render()
	has(t, short, "1 item is yours until", "nothing else waiting; "+pointer)

	s.must(s.sales, "add", verb.Args{"queue": "research", "payload": "Hooli"})
	whole := s.must(s.writer, "take", verb.Args{"queue": "research", "request_id": "b"}).Render()
	has(t, whole, "nothing else waiting")
	hasNot(t, whole, "wait=50s")

	s.must(s.sales, "add", verb.Args{"queue": "research", "payload": "Initech"})
	s.must(s.sales, "add", verb.Args{"queue": "research", "payload": "Globex"})
	left := s.must(s.writer, "take", verb.Args{"queue": "research", "n": 1, "request_id": "c"}).Render()
	has(t, left, "1 left for any taker")
	hasNot(t, left, "wait=50s")
}

func TestListAndReadPointATakerAtWaitWhenNothingWaits(t *testing.T) {
	s := newScene(t)
	s.must(s.keeper, "create", verb.Args{"name": "vetting", "takers": []any{"@vetters"}})
	s.must(s.keeper, "create", verb.Args{"name": "writing"})
	vetting := "wait: with wait=50s a take waits up to 50s for an item: queue op=take queue=vetting wait=50s"
	for _, op := range []struct {
		name string
		args verb.Args
	}{{"list", nil}, {"read", verb.Args{"queue": "vetting"}}} {
		has(t, s.must(s.vetter, op.name, op.args).Render(), vetting)
		// The scout sees vetting and adds to it, but does not take.
		hasNot(t, s.must(s.scout, op.name, op.args).Render(), "queue=vetting wait=50s")
	}

	// With work to take, the list offers the take and no wait.
	s.must(s.sales, "add", verb.Args{"queue": "writing", "payload": "Acme"})
	hasNot(t, s.must(s.vetter, "list", nil).Render(), "wait=50s")
	has(t, s.must(s.vetter, "read", verb.Args{"queue": "vetting"}).Render(), vetting)

	s.must(s.keeper, "change", verb.Args{"queue": "vetting", "paused": true})
	hasNot(t, s.must(s.vetter, "read", verb.Args{"queue": "vetting"}).Render(), "wait=50s")
}
