package queue_test

import (
	"context"
	"database/sql"
	"regexp"
	"strings"
	"testing"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/issue"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/queue"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb/verbtest"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// A bot that took three and could do one had only fail,
// which counted an attempt, or the lease's end. Release gives them back
// in their place with no attempt counted, and is the take's undo.
func TestReleaseGivesItemsBackWithNoAttemptCounted(t *testing.T) {
	s := newScene(t)
	s.line()
	for _, c := range []string{"Hooli", "Initech", "Umbrella"} {
		s.must(s.sales, "add", verb.Args{"queue": "research", "payload": c})
	}
	took := s.must(s.scout, "take", verb.Args{"queue": "research", "n": 3, "request_id": "a"}).Render()
	has(t, took, "undo:       queue op=release items=[1, 2, 3]")
	one := s.must(s.scout, "release", verb.Args{"id": 2, "note": "took one too many"}).Render()
	has(t, one, "i2 taken → waiting in research, attempt 0 of 2", "the take's attempt given back")
	if s.state(2) != "waiting" {
		t.Fatalf("i2 is %s", s.state(2))
	}
	again := s.must(s.writer, "take", verb.Args{"queue": "research", "request_id": "b"}).Render()
	has(t, again, "i2 · attempt 1 of 2", "it was released at ", "took one too many")
	// No id: every item the caller holds.
	has(t, s.must(s.scout, "release", nil).Render(), "queue release  i1, i3")
	if s.state(1) != "waiting" || s.state(3) != "waiting" {
		t.Fatalf("a release of all left i1 %s, i3 %s", s.state(1), s.state(3))
	}
	// A manager releases another bot's item and is told whose it was.
	other := s.must(s.keeper, "release", verb.Args{"id": 2}).Render()
	has(t, other, "held by writer until now")
	// A bot that holds nothing changes nothing.
	before := s.puts()
	has(t, s.must(s.scout, "release", nil).Render(), "you hold no items")
	if s.puts() != before {
		t.Fatal("an empty release uploaded")
	}
	// Another bot's item is not released by a bot that does not manage.
	s.must(s.writer, "take", verb.Args{"queue": "research", "request_id": "c"})
	verbtest.Want(t, s.do(s.sales, "release", verb.Args{"id": 1}), obs.NoManageGrant)
	read := s.must(s.keeper, "read", verb.Args{"id": 2}).Render()
	has(t, read, "research · released by scout: \"took one too many\"")
	// Whose hold a release ended is named when another
	// released it.
	has(t, read, "research · released by you, held by writer")
	has(t, s.must(s.writer, "take", verb.Args{"queue": "research", "request_id": "d"}).Render(), "it was released by keeper at ")
}

// A vetter's finish offered queue op=requeue as its undo,
// which needs manage; an adder was told it could not drop its own
// mistaken add. Undo lines offer only what the caller can do.
func TestUndoLinesOfferOnlyWhatTheCallerCanDo(t *testing.T) {
	s := newScene(t)
	s.line()
	add := s.must(s.sales, "add", verb.Args{"queue": "research", "payload": "Hooli"}).Render()
	has(t, add, "undo:       queue op=drop id=1 why=…  (you may drop an item you added while nobody has taken it)")
	s.must(s.sales, "drop", verb.Args{"id": 1, "why": "added by mistake"})
	s.must(s.sales, "add", verb.Args{"queue": "research", "payload": "Initech"})
	verbtest.Want(t, s.do(s.writer, "drop", verb.Args{"id": 2, "why": "not mine"}), obs.NoManageGrant)
	s.must(s.scout, "take", verb.Args{"queue": "research", "request_id": "a"})
	s.must(s.scout, "release", verb.Args{"id": 2})
	// Once taken, even released, it is the managers' to drop.
	verbtest.Want(t, s.do(s.sales, "drop", verb.Args{"id": 2, "why": "changed my mind"}), obs.NoManageGrant)
	s.must(s.scout, "take", verb.Args{"queue": "research", "request_id": "b"})
	done := s.must(s.scout, "finish", verb.Args{"id": 2, "result": "done"}).Render()
	has(t, done, "undo:       final for you: only @keeper (custodian), the librarian and the Chief of Staff can requeue it")
	if strings.Contains(done, "queue op=requeue") {
		t.Errorf("a taker without manage is offered requeue:\n%s", done)
	}
}

// A vetter failing a lead whose problem was already an open
// issue was offered issue op=open. The fail names the issue instead.
func TestAFailNamesTheIssueAlreadyOpen(t *testing.T) {
	s := newScene(t)
	s.line()
	s.must(s.sales, "add", verb.Args{"queue": "research", "payload": "Hooli", "key": "lead-4"})
	verbtest.Want(t, s.Do(s.A, s.keeper, issue.Verb, "open", verb.Args{"title": "lead-4 has no phone"}), obs.OK)
	took := s.must(s.scout, "take", verb.Args{"queue": "research", "request_id": "a"}).Render()
	// The take says so first, before the work is done.
	has(t, took, "  already reported: #issues/1 concerns this item; issue op=comment id=1 adds to it rather than open another")
	failed := s.must(s.scout, "fail", verb.Args{"id": 1, "reason": "no phone", "retry": false}).Render()
	has(t, failed, "already reported: #issues/1; issue op=comment adds to it rather than open another", "issue op=comment id=1 body=…")
	if strings.Contains(failed, "issue op=open") {
		t.Errorf("the fail offers a second issue:\n%s", failed)
	}
}

// A queue's description was cut mid-word ("with a ver"). A
// take shows it whole; the plate cuts it at a sentence end and names the
// call that shows it.
func TestADescriptionIsNeverCutMidWord(t *testing.T) {
	s := newScene(t)
	desc := "One lead from sales_leads with 5 or more staff; smaller ones are left out. " +
		strings.Repeat("Check the website loads and the phone has an area code. ", 8) + "Done means a verdict with a reason."
	s.must(s.keeper, "create", verb.Args{"name": "vetting", "description": desc})
	s.must(s.sales, "add", verb.Args{"queue": "vetting", "payload": "Hooli"})
	s.must(s.sales, "add", verb.Args{"queue": "vetting", "payload": "Initech"})
	took := s.must(s.scout, "take", verb.Args{"queue": "vetting", "request_id": "a"}).Render()
	has(t, took, "Done means a verdict with a reason.")
	plate := verbtest.Read(s.World, func(ctx context.Context, conn *sql.Conn) (string, error) {
		p, _, err := queue.Plate(ctx, conn, workspace.Caller{ID: "p_writer", Name: "writer", Kind: store.KindBot, Rank: store.RankWorking, Groups: []string{"everyone"}}, s.Clock.Now())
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

// An empty queue gave no sign whether it had drained or was
// never fed.
func TestAnEmptyQueueSaysWhenItLastHadWork(t *testing.T) {
	s := newScene(t)
	s.line()
	verbtest.Want(t, s.do(s.scout, "take", verb.Args{"queue": "research", "request_id": "a"}), obs.OK)
	has(t, s.must(s.scout, "take", verb.Args{"queue": "research", "request_id": "b"}).Render(), "nothing has ever been added")
	s.must(s.sales, "add", verb.Args{"queue": "research", "payload": "Hooli"})
	s.must(s.scout, "take", verb.Args{"queue": "research", "request_id": "c"})
	s.must(s.scout, "finish", verb.Args{"id": 1, "result": "done"})
	// The empty take says it on a supply line, with how
	// long ago.
	has(t, s.must(s.scout, "take", verb.Args{"queue": "research", "request_id": "d"}).Render(), "supply: last added by @sales-bot just now, 1 in all")
	for _, text := range []string{
		s.must(s.scout, "list", nil).Render(),
		s.must(s.scout, "read", verb.Args{"queue": "research"}).Render(),
	} {
		if !regexp.MustCompile(`last added \d\d:\d\d UTC by @sales-bot, 1 in all`).MatchString(text) {
			t.Errorf("no last added:\n%s", text)
		}
	}
}

// An item's journey across queues shows the parts in queues the caller
// may read, and says which part is hidden.
func TestAJourneySaysWhichPartIsHidden(t *testing.T) {
	s := newScene(t)
	s.line()
	s.must(s.keeper, "create", verb.Args{"name": "inbox", "takers": []any{"@vetters"}})
	verbtest.Want(t, s.Do(s.A, s.keeper, s.lib, "revoke", verb.Args{"who": "@everyone", "level": "read", "on": "queues/inbox/"}), obs.OK)
	s.must(s.vetter, "add", verb.Args{"queue": "inbox", "payload": "Hooli"})
	s.must(s.vetter, "take", verb.Args{"queue": "inbox", "request_id": "a"})
	s.must(s.vetter, "finish", verb.Args{"id": 1, "result": "worth writing up", "pass": "writing"})
	read := s.must(s.writer, "read", verb.Args{"id": 2}).Render()
	has(t, read, "hidden: they are in queue inbox, and no Grant gives you read on queues/inbox/", "writing · added")
	if strings.Contains(read, "inbox · taken") {
		t.Errorf("a hidden queue's events are shown:\n%s", read)
	}
	whole := s.must(s.keeper, "read", verb.Args{"id": 2}).Render()
	has(t, whole, "inbox · taken")
}
