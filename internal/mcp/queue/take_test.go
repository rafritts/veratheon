package queue_test

import (
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/rafritts/veratheon/internal/mcp/verb"
)

// An empty take says when the soonest item may come, to the second when it
// is close.
func TestAnEmptyTakeSaysWhenTheSoonestItemMayCome(t *testing.T) {
	s := newScene(t)
	s.must(s.human, "create", verb.Args{"name": "vetting", "lease": "5m"})
	s.must(s.human, "add", verb.Args{"queue": "vetting", "payload": "Hooli"})
	s.must(s.human, "add", verb.Args{"queue": "vetting", "payload": "Initech", "not_before": "1h"})
	took := s.must(s.tyrant, "take", verb.Args{"queue": "vetting", "request_id": "a"}).Render()
	s.Clock.Advance(4*time.Minute + 49*time.Second)
	empty := s.must(s.human, "take", verb.Args{"queue": "vetting", "request_id": "b"}).Render()
	if !regexp.MustCompile(`1 taken by others \(tyrant holds 1 item\); the soonest lease runs until \d\d:\d\d:\d\d UTC, in 11 s,`).MatchString(empty) {
		t.Errorf("the empty take does not say who holds the item and when the lease ends, to the second:\n%s", empty)
	}
	has(t, empty, "a take with wait=12s takes it as it lapses")
	has(t, empty, "1 waiting for a later time, the first ready in 55 minutes, at ")
	if !regexp.MustCompile(`yours until \d\d:\d\d:\d\d UTC, in 5 min`).MatchString(took) {
		t.Errorf("the take does not tell its lease end to the second with the span:\n%s", took)
	}
}

// A lease ending past the longest wait says when it lapses, then from when
// to send the waiting take.
func TestAnEmptyTakeSaysWhenToWaitForALeaseFarOff(t *testing.T) {
	s := newScene(t)
	s.must(s.human, "create", verb.Args{"name": "vetting", "lease": "5m"})
	s.must(s.human, "add", verb.Args{"queue": "vetting", "payload": "Hooli"})
	s.must(s.tyrant, "take", verb.Args{"queue": "vetting", "request_id": "a"})
	empty := s.must(s.human, "take", verb.Args{"queue": "vetting", "wait": "5s", "request_id": "b"}).Render()
	if !regexp.MustCompile(`tyrant holds 1 item\).*it lapses at \d\d:\d\d:\d\d UTC, past the longest wait \(50s\); a take with wait=50s sent from \d\d:\d\d:\d\d UTC on catches it`).MatchString(empty) {
		t.Errorf("the empty take does not say when to wait for the lease:\n%s", empty)
	}
}

// A take shows up to 1.5 KB of a passed item's result, names the call that
// shows the rest, and shares the budget when many items come at once.
func TestATakeShowsTheResultItWasPassedWith(t *testing.T) {
	s := newScene(t)
	s.line()
	long := strings.Repeat("criterion: the lead must have a working website. ", 60) // ~3 KB
	for _, c := range []string{"Hooli", "Initech"} {
		s.must(s.human, "add", verb.Args{"queue": "research", "payload": c})
	}
	s.must(s.tyrant, "take", verb.Args{"queue": "research", "n": 2, "request_id": "a"})
	s.must(s.tyrant, "finish", verb.Args{"items": []any{
		map[string]any{"id": 1, "result": "Hooli: short and whole", "pass": "writing"},
		map[string]any{"id": 2, "result": long, "pass": "writing"},
	}})
	text := s.must(s.tyrant, "take", verb.Args{"queue": "writing", "n": 2, "request_id": "b"}).Render()
	has(t, text, "its result:\n    Hooli: short and whole", "more: queue op=read id=2 shows it whole)",
		"the result passed with i4 is shortened to 1.5 KB here",
		`to send back where it came from, add "pass":"<queue>" to an item in items=, or pass= beside items= for all: research.`)
	if n := strings.Count(text, "criterion:"); n < 25 || n > 35 {
		t.Errorf("want about 1.5 KB of the long result, got %d sentences:\n%s", n, text)
	}
	read := s.must(s.tyrant, "read", verb.Args{"id": 2}).Render()
	if strings.Count(read, "criterion:") < 60 {
		t.Errorf("the call named does not show the result whole:\n%s", read)
	}
}

// Extending one item while holding others names the ones left on their old
// lease and the call that extends them all.
func TestAnExtendNamesTheItemsItLeftAlone(t *testing.T) {
	s := newScene(t)
	s.line()
	for _, c := range []string{"Hooli", "Initech", "Umbrella"} {
		s.must(s.human, "add", verb.Args{"queue": "research", "payload": c})
	}
	s.must(s.tyrant, "take", verb.Args{"queue": "research", "n": 3, "request_id": "a"})
	s.Clock.Advance(29 * time.Minute)
	text := s.must(s.tyrant, "extend", verb.Args{"id": 1, "note": "halfway"}).Render()
	if !regexp.MustCompile(`still on their old lease: i2 until \d\d:\d\d:\d\d UTC, in 1 min, i3 until \d\d:\d\d:\d\d UTC, in 1 min;`).MatchString(text) {
		t.Errorf("the extend does not name the items it left:\n%s", text)
	}
	has(t, text, `queue op=extend items=[1, 2, 3] note=…`)
	all := s.must(s.tyrant, "extend", verb.Args{"items": []any{1, 2, 3}}).Render()
	if strings.Contains(all, "still on their old lease") {
		t.Errorf("an extend of every item held names some as left:\n%s", all)
	}
}

// A take of three and a take of four print the finish call's items= the
// same way, unescaped, and the list filled in is accepted.
func TestATakeOfAnySizePrintsItemsTheSameWay(t *testing.T) {
	s := newScene(t)
	s.line()
	for _, c := range []string{"Hooli", "Initech", "Umbrella", "Pied Piper", "Aviato", "Raviga", "Bachman"} {
		s.must(s.human, "add", verb.Args{"queue": "research", "payload": c})
	}
	three := s.must(s.tyrant, "take", verb.Args{"queue": "research", "n": 3, "request_id": "a"}).Render()
	has(t, three, `queue op=finish items=[{"id":1,"result":"…"},{"id":2,"result":"…"},{"id":3,"result":"…"}] request_id=<new>`)
	four := s.must(s.tyrant, "take", verb.Args{"queue": "research", "n": 4, "request_id": "b"}).Render()
	has(t, four, `queue op=finish items=[{"id":4,"result":"…"},{"id":5,"result":"…"},{"id":6,"result":"…"},…] request_id=<new>`)
	hasNot(t, four, `items="[`, `\"id\"`)
	var items []any
	for id := 4; id <= 7; id++ {
		items = append(items, map[string]any{"id": id, "result": "done"})
	}
	s.must(s.tyrant, "finish", verb.Args{"items": items, "request_id": "c"})
}
