package queue_test

import (
	"context"
	"database/sql"
	"regexp"
	"strings"
	"testing"

	"github.com/rafritts/veratheon/internal/mcp/issue"
	"github.com/rafritts/veratheon/internal/mcp/queue"
	"github.com/rafritts/veratheon/internal/mcp/verb"
	"github.com/rafritts/veratheon/internal/mcp/verb/verbtest"
	"github.com/rafritts/veratheon/internal/obs"
)

// Release gives items back in their place with no attempt counted, and is
// the take's undo. The human may release Tyrant's item; Tyrant cannot
// release the human's live-leased item.
func TestReleaseGivesItemsBackWithNoAttemptCounted(t *testing.T) {
	s := newScene(t)
	s.line()
	for _, c := range []string{"Hooli", "Initech", "Umbrella"} {
		s.must(s.human, "add", verb.Args{"queue": "research", "payload": c})
	}
	took := s.must(s.tyrant, "take", verb.Args{"queue": "research", "n": 3, "request_id": "a"}).Render()
	has(t, took, "undo:       queue op=release items=[1, 2, 3]")
	one := s.must(s.tyrant, "release", verb.Args{"id": 2, "note": "took one too many"}).Render()
	has(t, one, "i2 taken → waiting in research, attempt 0 of 2", "the take's attempt given back")
	if s.state(2) != "waiting" {
		t.Fatalf("i2 is %s", s.state(2))
	}
	again := s.must(s.tyrant, "take", verb.Args{"queue": "research", "request_id": "b"}).Render()
	has(t, again, "i2 · attempt 1 of 2", "it was released at ", "took one too many")
	// No id: every item the caller holds.
	has(t, s.must(s.tyrant, "release", nil).Render(), "queue release  i1, i2, i3")
	if s.state(1) != "waiting" || s.state(2) != "waiting" || s.state(3) != "waiting" {
		t.Fatalf("a release of all left i1 %s, i2 %s, i3 %s", s.state(1), s.state(2), s.state(3))
	}
	// The human releases Tyrant's item and is told whose it was.
	s.must(s.tyrant, "take", verb.Args{"queue": "research", "request_id": "c"})
	other := s.must(s.human, "release", verb.Args{"id": 1}).Render()
	has(t, other, "held by tyrant until now")
	// Holding nothing changes nothing.
	before := s.puts()
	has(t, s.must(s.tyrant, "release", nil).Render(), "you hold no items")
	if s.puts() != before {
		t.Fatal("an empty release uploaded")
	}
	// The human's live-leased item is not released by Tyrant (lease_lost since tyrant previously held i1).
	s.must(s.human, "take", verb.Args{"queue": "research", "request_id": "d"})
	verbtest.Want(t, s.do(s.tyrant, "release", verb.Args{"id": 1}), obs.LeaseLost)
	read := s.must(s.human, "read", verb.Args{"id": 1}).Render()
	has(t, read, "research · released by you, held by tyrant")
	has(t, s.must(s.tyrant, "take", verb.Args{"queue": "research", "request_id": "e"}).Render(), "i2")
}

// Undo lines offer the direct requeue / drop calls.
func TestUndoLinesOfferRequeueAndDrop(t *testing.T) {
	s := newScene(t)
	s.line()
	add := s.must(s.tyrant, "add", verb.Args{"queue": "research", "payload": "Hooli"}).Render()
	has(t, add, "undo:       queue op=drop id=1 why=…")
	s.must(s.tyrant, "drop", verb.Args{"id": 1, "why": "added by mistake"})
	s.must(s.tyrant, "add", verb.Args{"queue": "research", "payload": "Initech"})
	s.must(s.tyrant, "take", verb.Args{"queue": "research", "request_id": "a"})
	done := s.must(s.tyrant, "finish", verb.Args{"id": 2, "result": "done"}).Render()
	has(t, done, "undo:       a finished item is not reopened: queue op=requeue id=2 why=… puts it back")
}

// Failing an item whose problem is already an open issue names the issue
// instead of offering issue op=open.
func TestAFailNamesTheIssueAlreadyOpen(t *testing.T) {
	s := newScene(t)
	s.line()
	s.must(s.human, "add", verb.Args{"queue": "research", "payload": "Hooli", "key": "lead-4"})
	verbtest.Want(t, s.Do(s.A, s.human, issue.Verb, "open", verb.Args{"title": "lead-4 has no phone"}), obs.OK)
	took := s.must(s.tyrant, "take", verb.Args{"queue": "research", "request_id": "a"}).Render()
	has(t, took, "  already reported: #issues/1 concerns this item; issue op=comment id=1 adds to it rather than open another")
	failed := s.must(s.tyrant, "fail", verb.Args{"id": 1, "reason": "no phone", "retry": false}).Render()
	has(t, failed, "already reported: #issues/1; issue op=comment adds to it rather than open another", "issue op=comment id=1 body=…")
	if strings.Contains(failed, "issue op=open") {
		t.Errorf("the fail offers a second issue:\n%s", failed)
	}
}

// A take shows the description whole; the plate cuts it at a sentence end
// and names the call that shows it.
func TestADescriptionIsNeverCutMidWord(t *testing.T) {
	s := newScene(t)
	desc := "One lead from general_leads with 5 or more staff; smaller ones are left out. " +
		strings.Repeat("Check the website loads and the phone has an area code. ", 8) + "Done means a verdict with a reason."
	s.must(s.human, "create", verb.Args{"name": "vetting", "description": desc})
	s.must(s.human, "add", verb.Args{"queue": "vetting", "payload": "Hooli"})
	s.must(s.human, "add", verb.Args{"queue": "vetting", "payload": "Initech"})
	took := s.must(s.tyrant, "take", verb.Args{"queue": "vetting", "request_id": "a"}).Render()
	has(t, took, "Done means a verdict with a reason.")
	plate := verbtest.Read(s.World, func(ctx context.Context, conn *sql.Conn) (string, error) {
		p, _, err := queue.Plate(ctx, conn, tyrantCaller(), s.Clock.Now())
		return p, err
	})
	m := regexp.MustCompile(`vetting, done means: (.*)`).FindStringSubmatch(plate)
	if m == nil {
		t.Fatalf("no done means on the plate:\n%s", plate)
	}
	if !strings.HasSuffix(m[1], ". (whole: queue op=read queue=vetting)") {
		t.Errorf("the plate's done means is not cut at a sentence end with the call:\n%s", m[1])
	}
}

// An empty queue says when it last had work and how much in all.
func TestAnEmptyQueueSaysWhenItLastHadWork(t *testing.T) {
	s := newScene(t)
	s.line()
	verbtest.Want(t, s.do(s.tyrant, "take", verb.Args{"queue": "research", "request_id": "a"}), obs.OK)
	has(t, s.must(s.tyrant, "take", verb.Args{"queue": "research", "request_id": "b"}).Render(), "nothing has ever been added")
	s.must(s.human, "add", verb.Args{"queue": "research", "payload": "Hooli"})
	s.must(s.tyrant, "take", verb.Args{"queue": "research", "request_id": "c"})
	s.must(s.tyrant, "finish", verb.Args{"id": 1, "result": "done"})
	has(t, s.must(s.tyrant, "take", verb.Args{"queue": "research", "request_id": "d"}).Render(), "supply: last added by @human just now, 1 in all")
	for _, text := range []string{
		s.must(s.tyrant, "list", nil).Render(),
		s.must(s.tyrant, "read", verb.Args{"queue": "research"}).Render(),
	} {
		if !regexp.MustCompile(`last added \d\d:\d\d UTC by @human, 1 in all`).MatchString(text) {
			t.Errorf("no last added:\n%s", text)
		}
	}
}
