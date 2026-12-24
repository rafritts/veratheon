package queue_test

import (
	"testing"

	"github.com/rafritts/veratheon/internal/mcp/issue"
	"github.com/rafritts/veratheon/internal/mcp/verb"
	"github.com/rafritts/veratheon/internal/mcp/verb/verbtest"
	"github.com/rafritts/veratheon/internal/obs"
)

// vettingLine is vetting (a description that says to open an issue) passing
// to outreach, with four leads added.
func (s *scene) vettingLine() string {
	s.T.Helper()
	made := s.must(s.human, "create", verb.Args{"name": "vetting", "description": "One lead. If it is bad, open an issue."}).Render()
	s.must(s.human, "create", verb.Args{"name": "outreach"})
	for _, p := range []string{"a", "b", "c", "d"} {
		s.must(s.human, "add", verb.Args{"queue": "vetting", "payload": p})
	}
	return made
}

// An item sent back reads as sent back in a listing of done items and in
// its own read.
func TestASentBackItemReadsAsSentBackInListings(t *testing.T) {
	s := newScene(t)
	s.vettingLine()
	s.must(s.tyrant, "take", verb.Args{"queue": "vetting", "request_id": "v"})
	s.must(s.tyrant, "finish", verb.Args{"id": 1, "result": "good lead", "pass": "outreach"})
	s.must(s.tyrant, "take", verb.Args{"queue": "outreach", "request_id": "w"})
	back := s.must(s.tyrant, "finish", verb.Args{"id": 5, "result": "undraftable", "pass": "vetting"}).Render()
	has(t, back, "queue finish  i5  (sent back) · 1 item sent back to vetting",
		`i5 taken → sent back where it came from, result "undraftable" · i6 waiting in vetting for its next taker`)
	hasNot(t, back, "→ done")
	done := s.must(s.tyrant, "read", verb.Args{"queue": "outreach", "state": "done"}).Render()
	has(t, done, "i5     sent back just now by you")
	hasNot(t, done, "done just now")
	has(t, s.must(s.tyrant, "read", verb.Args{"id": 5}).Render(), "i5     sent back just now by you")
	has(t, s.must(s.tyrant, "read", verb.Args{"queue": "outreach"}).Render(), "1 done (1 sent back to vetting)")
	has(t, s.must(s.tyrant, "list", verb.Args{}).Render(), "1 done (1 passed on to outreach)", "1 done (1 sent back to vetting)")
	// Passed on, not back: still done.
	has(t, s.must(s.tyrant, "read", verb.Args{"queue": "vetting", "state": "done"}).Render(), "i1     done just now by you")
}

// "7 still waiting" read as 7 more for this taker.
func TestATakeSaysWhatIsLeftIsForAnyTaker(t *testing.T) {
	s := newScene(t)
	s.vettingLine()
	took := s.must(s.tyrant, "take", verb.Args{"queue": "vetting", "request_id": "v"}).Render()
	has(t, took, "· 3 left for any taker, oldest just now")
	hasNot(t, took, "still waiting")
}

// A fail repeats its reason.
func TestAFailRepeatsItsReason(t *testing.T) {
	s := newScene(t)
	s.vettingLine()
	s.must(s.tyrant, "take", verb.Args{"queue": "vetting", "n": 2, "request_id": "v"})
	has(t, s.must(s.tyrant, "fail", verb.Args{"id": 1, "reason": "site down"}).Render(),
		`i1 taken → waiting at the back of the line for attempt 2 of 3, reason "site down"`)
	has(t, s.must(s.tyrant, "fail", verb.Args{"id": 2, "reason": "no phone", "retry": false}).Render(),
		`i2 taken → stuck (you set it aside: retry=false), reason "no phone": requeue it`)
}

// A pass says the next taker is shown the result.
func TestAPassSaysTheNextTakerIsShownTheResult(t *testing.T) {
	s := newScene(t)
	s.vettingLine()
	s.must(s.tyrant, "take", verb.Args{"queue": "vetting", "n": 3, "request_id": "v"})
	has(t, s.must(s.tyrant, "finish", verb.Args{"id": 1, "result": "good", "pass": "outreach"}).Render(),
		"1 item passed on to outreach · the next taker is shown this result")
	has(t, s.must(s.tyrant, "finish", verb.Args{"items": []any{map[string]any{"id": 2}, map[string]any{"id": 3}}, "result": "good", "pass": "outreach"}).Render(),
		"2 items passed on to outreach · the next takers are shown the results")
	hasNot(t, s.must(s.tyrant, "finish", verb.Args{"id": 1, "result": "good"}).Render(), "is shown")
}

// A queue's read names the call for done items when any exist.
func TestAReadNamesTheCallForDoneItems(t *testing.T) {
	s := newScene(t)
	s.vettingLine()
	const call = "queue op=read queue=vetting state=done"
	hasNot(t, s.must(s.tyrant, "read", verb.Args{"queue": "vetting"}).Render(), call)
	s.must(s.tyrant, "take", verb.Args{"queue": "vetting", "request_id": "v"})
	s.must(s.tyrant, "finish", verb.Args{"id": 1, "result": "good"})
	has(t, s.must(s.tyrant, "read", verb.Args{"queue": "vetting"}).Render(), call)
	hasNot(t, s.must(s.tyrant, "read", verb.Args{"queue": "vetting", "state": "done"}).Render(), call)
}

// A stuck refusal says it does not come back by itself.
func TestTheStuckRefusalSaysItDoesNotComeBackByItself(t *testing.T) {
	s := newScene(t)
	s.vettingLine()
	s.must(s.tyrant, "take", verb.Args{"queue": "vetting", "request_id": "v"})
	s.must(s.tyrant, "fail", verb.Args{"id": 1, "reason": "no phone", "retry": false})
	a := s.do(s.tyrant, "extend", verb.Args{"id": 1, "note": "x"})
	verbtest.Want(t, a, obs.Conflict)
	has(t, a.Render(), "i1 is stuck and does not come back by itself: queue op=requeue id=1 why=… returns it")
	hasNot(t, a.Render(), "never taken again")
}

// When the description asks for an issue and one is already open, fail says
// commenting on it is the issue the description asks for.
func TestAFailSaysTheCommentIsTheIssueTheDescriptionAsksFor(t *testing.T) {
	s := newScene(t)
	s.vettingLine()
	verbtest.Want(t, s.Do(s.A, s.human, issue.Verb, "open", verb.Args{"title": "bad lead", "from": "#queues/vetting/1"}), obs.OK)
	s.must(s.tyrant, "take", verb.Args{"queue": "vetting", "request_id": "v"})
	has(t, s.must(s.tyrant, "fail", verb.Args{"id": 1, "reason": "no phone", "retry": false}).Render(),
		"already reported: #issues/1; issue op=comment adds to it, and is the issue the description asks for here")
}

// queue op=list mine=true says where the items you added stand.
func TestMineSaysWhereTheItemsYouAddedStand(t *testing.T) {
	s := newScene(t)
	s.vettingLine()
	s.must(s.tyrant, "take", verb.Args{"queue": "vetting", "request_id": "v"})
	s.must(s.tyrant, "finish", verb.Args{"id": 1, "result": "good", "pass": "outreach"})
	has(t, s.must(s.human, "list", verb.Args{"mine": true}).Render(), "You hold no items.\nyou added 4 items to vetting: 3 waiting · 1 done")
	s.must(s.human, "take", verb.Args{"queue": "outreach", "request_id": "w"})
	has(t, s.must(s.tyrant, "list", verb.Args{"mine": true}).Render(), "you added 1 item to outreach: 1 taken")
	mine := s.must(s.human, "list", verb.Args{"mine": true}).Render()
	has(t, mine, "you hold 1 item", "you added 4 items to vetting")
}
