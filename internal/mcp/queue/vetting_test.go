package queue_test

import (
	"testing"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/issue"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb/verbtest"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

// vettingLine is vetting (adders @sweepers, takers @vetters, a description
// that says to open an issue) passing to outreach, with four leads added.
func (s *scene) vettingLine() string {
	s.T.Helper()
	made := s.must(s.keeper, "create", verb.Args{"name": "vetting", "takers": []any{"@vetters"}, "adders": []any{"@sweepers"},
		"description": "One lead. If it is bad, open an issue."}).Render()
	s.must(s.keeper, "create", verb.Args{"name": "outreach", "takers": []any{"@writer"}})
	for _, p := range []string{"a", "b", "c", "d"} {
		s.must(s.sales, "add", verb.Args{"queue": "vetting", "payload": p})
	}
	return made
}

// An item sent back read "done … by writer" in a listing of
// done items and in its own read.
func TestASentBackItemReadsAsSentBackInListings(t *testing.T) {
	s := newScene(t)
	s.vettingLine()
	s.must(s.vetter, "take", verb.Args{"queue": "vetting", "request_id": "v"})
	s.must(s.vetter, "finish", verb.Args{"id": 1, "result": "good lead", "pass": "outreach"})
	s.must(s.writer, "take", verb.Args{"queue": "outreach", "request_id": "w"})
	s.must(s.writer, "finish", verb.Args{"id": 5, "result": "undraftable", "pass": "vetting"})
	done := s.must(s.writer, "read", verb.Args{"queue": "outreach", "state": "done"}).Render()
	has(t, done, "i5     sent back just now by you")
	hasNot(t, done, "done just now")
	has(t, s.must(s.writer, "read", verb.Args{"id": 5}).Render(), "i5     sent back just now by you")
	// Passed on, not back: still done.
	has(t, s.must(s.vetter, "read", verb.Args{"queue": "vetting", "state": "done"}).Render(), "i1     done just now by you")
}

// A create with adders= suggested making the Rule it had
// just made.
func TestACreateWithAddersDoesNotSuggestTheRuleItMade(t *testing.T) {
	s := newScene(t)
	hasNot(t, s.vettingLine(), "library op=rule action=add")
	has(t, s.must(s.keeper, "create", verb.Args{"name": "open"}).Render(), "library op=rule action=add on=queues/open/ kind=…")
}

// "7 still waiting" read as 7 more for this bot.
func TestATakeSaysWhatIsLeftIsForAnyTaker(t *testing.T) {
	s := newScene(t)
	s.vettingLine()
	took := s.must(s.vetter, "take", verb.Args{"queue": "vetting", "request_id": "v"}).Render()
	has(t, took, "· 3 left for any taker, oldest just now")
	hasNot(t, took, "still waiting")
}

// A finish repeats its result, a fail did not repeat its
// reason.
func TestAFailRepeatsItsReason(t *testing.T) {
	s := newScene(t)
	s.vettingLine()
	s.must(s.vetter, "take", verb.Args{"queue": "vetting", "n": 2, "request_id": "v"})
	has(t, s.must(s.vetter, "fail", verb.Args{"id": 1, "reason": "site down"}).Render(),
		`i1 taken → waiting at the back of the line for attempt 2 of 3, reason "site down"`)
	has(t, s.must(s.vetter, "fail", verb.Args{"id": 2, "reason": "no phone", "retry": false}).Render(),
		`i2 taken → stuck (you set it aside: retry=false), reason "no phone": a manager requeues it`)
}

// A bot spent a call checking that the next taker would see
// the result it passed on.
func TestAPassSaysTheNextTakerIsShownTheResult(t *testing.T) {
	s := newScene(t)
	s.vettingLine()
	s.must(s.vetter, "take", verb.Args{"queue": "vetting", "n": 3, "request_id": "v"})
	has(t, s.must(s.vetter, "finish", verb.Args{"id": 1, "result": "good", "pass": "outreach"}).Render(),
		"1 item passed on to outreach · the next taker is shown this result")
	has(t, s.must(s.vetter, "finish", verb.Args{"items": []any{map[string]any{"id": 2}, map[string]any{"id": 3}}, "result": "good", "pass": "outreach"}).Render(),
		"2 items passed on to outreach · the next takers are shown the results")
	hasNot(t, s.must(s.vetter, "finish", verb.Args{"id": 1, "result": "good"}).Render(), "is shown")
}

// A queue's read gave a done count and no way to see them.
func TestAReadNamesTheCallForDoneItems(t *testing.T) {
	s := newScene(t)
	s.vettingLine()
	const call = "queue op=read queue=vetting state=done"
	hasNot(t, s.must(s.vetter, "read", verb.Args{"queue": "vetting"}).Render(), call)
	s.must(s.vetter, "take", verb.Args{"queue": "vetting", "request_id": "v"})
	s.must(s.vetter, "finish", verb.Args{"id": 1, "result": "good"})
	has(t, s.must(s.vetter, "read", verb.Args{"queue": "vetting"}).Render(), call)
	hasNot(t, s.must(s.vetter, "read", verb.Args{"queue": "vetting", "state": "done"}).Render(), call)
}

// Since stuck items came back by a manager's requeue, a refusal still said
// one is "never taken again".
func TestTheStuckRefusalSaysItDoesNotComeBackByItself(t *testing.T) {
	s := newScene(t)
	s.vettingLine()
	s.must(s.vetter, "take", verb.Args{"queue": "vetting", "request_id": "v"})
	s.must(s.vetter, "fail", verb.Args{"id": 1, "reason": "no phone", "retry": false})
	a := s.do(s.vetter, "extend", verb.Args{"id": 1, "note": "x"})
	verbtest.Want(t, a, obs.Conflict)
	has(t, a.Render(), "i1 is stuck and does not come back by itself: only a manager's queue op=requeue id=1 returns it")
	hasNot(t, a.Render(), "never taken again")
}

// The description said to open an issue, the fail said to
// comment on the one open; the bot had to choose.
func TestAFailSaysTheCommentIsTheIssueTheDescriptionAsksFor(t *testing.T) {
	s := newScene(t)
	s.vettingLine()
	verbtest.Want(t, s.Do(s.A, s.keeper, issue.Verb, "open", verb.Args{"title": "bad lead", "from": "#queues/vetting/1"}), obs.OK)
	s.must(s.vetter, "take", verb.Args{"queue": "vetting", "request_id": "v"})
	has(t, s.must(s.vetter, "fail", verb.Args{"id": 1, "reason": "no phone", "retry": false}).Render(),
		"already reported: #issues/1; issue op=comment adds to it, and is the issue the description asks for here")
}

// A bot that had just added items was told only "You hold
// no items."
func TestMineSaysWhereTheItemsYouAddedStand(t *testing.T) {
	s := newScene(t)
	s.vettingLine()
	s.must(s.vetter, "take", verb.Args{"queue": "vetting", "request_id": "v"})
	s.must(s.vetter, "finish", verb.Args{"id": 1, "result": "good", "pass": "outreach"})
	has(t, s.must(s.sales, "list", verb.Args{"mine": true}).Render(), "You hold no items.\nyou added 4 items to vetting: 3 waiting · 1 done")
	s.must(s.writer, "take", verb.Args{"queue": "outreach", "request_id": "w"})
	has(t, s.must(s.vetter, "list", verb.Args{"mine": true}).Render(), "you added 1 item to outreach: 1 taken")
	mine := s.must(s.writer, "list", verb.Args{"mine": true}).Render()
	has(t, mine, "you hold 1 item")
	hasNot(t, mine, "you added")
}
