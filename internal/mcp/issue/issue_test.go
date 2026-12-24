package issue

import (
	"context"
	"database/sql"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rafritts/veratheon/internal/mcp/answer"
	"github.com/rafritts/veratheon/internal/mcp/note"
	"github.com/rafritts/veratheon/internal/mcp/verb"
	"github.com/rafritts/veratheon/internal/mcp/verb/verbtest"
	"github.com/rafritts/veratheon/internal/obs"
	"github.com/rafritts/veratheon/internal/storage/memstore"
	"github.com/rafritts/veratheon/internal/store"
	"github.com/rafritts/veratheon/internal/workspace"
)

var update = flag.Bool("update", false, "rewrite the golden files in testdata/")

func golden(t *testing.T, name, got string) {
	t.Helper()
	got = verbtest.Scrub(got) + "\n"
	path := filepath.Join("testdata", name+".golden")
	if *update {
		if err := os.MkdirAll("testdata", 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v (run with -update to create it)", err)
	}
	if string(want) != got {
		t.Fatalf("%s drifted; run with -update if intended.\n--- got\n%s--- want\n%s", path, got, want)
	}
}

func has(t *testing.T, text string, wants ...string) {
	t.Helper()
	for _, w := range wants {
		if !strings.Contains(text, w) {
			t.Errorf("missing %q in:\n%s", w, text)
		}
	}
}

func hasNot(t *testing.T, text string, nots ...string) {
	t.Helper()
	for _, w := range nots {
		if strings.Contains(text, w) {
			t.Errorf("unexpected %q in:\n%s", w, text)
		}
	}
}

type scene struct {
	*verbtest.World
	human, tyrant workspace.Credential
}

func newScene(t *testing.T) *scene {
	w := verbtest.New(t)
	s := &scene{World: w, human: w.Human(), tyrant: w.Tyrant()}
	verbtest.Want(t, s.Do(s.A, s.tyrant, note.Verb, "write", verb.Args{"path": "general/q3", "body": "# Q3\n\nThe figure is 41,200.\n"}), obs.OK)
	verbtest.Want(t, s.Do(s.A, s.human, note.Verb, "write", verb.Args{"path": "general/welcome", "body": "hello\n"}), obs.OK)
	return s
}

func (s *scene) do(cred workspace.Credential, op string, args verb.Args) answer.Answer {
	s.T.Helper()
	return s.Do(s.A, cred, Verb, op, args)
}

// The human opens an issue for Tyrant; a near repeat and a word-for-word
// repeat are refused before anything is written unless duplicate_ok, and a
// dry run says the same; the assignee sees it on its list, reads it, and
// closes it; the opener sees the close on its briefing plate.
func TestAnIssueFromOpenToClose(t *testing.T) {
	s := newScene(t)
	opened := s.do(s.human, "open", verb.Args{"title": "Q3 revenue totals disagree with the ledger",
		"body": "The figure in #general/q3 is 41,200; the ledger says 41,900. @tyrant please check.", "assign": "@tyrant", "labels": []any{"finance", "Bug"}})
	verbtest.Want(t, opened, obs.OK)
	golden(t, "open", opened.Render())

	s.Clock.Advance(time.Minute)
	near := s.do(s.tyrant, "open", verb.Args{"title": "Ledger totals for Q3 revenue look wrong"})
	verbtest.Want(t, near, obs.LikelyDuplicate)
	golden(t, "open_duplicate_near_refused", near.Render())
	if dry := s.do(s.tyrant, "open", verb.Args{"title": "Ledger totals for Q3 revenue look wrong", "dry_run": true}); dry.Render() != near.Render() {
		t.Errorf("dry run answers otherwise:\n%s", dry.Render())
	}
	near = s.do(s.tyrant, "open", verb.Args{"title": "Ledger totals for Q3 revenue look wrong", "duplicate_ok": true})
	verbtest.Want(t, near, obs.OK)
	golden(t, "open_duplicate_ok", near.Render())

	dup := s.do(s.tyrant, "open", verb.Args{"title": "The Q3 revenue totals disagree with the ledger!"})
	verbtest.Want(t, dup, obs.LikelyDuplicate)
	golden(t, "open_duplicate_refused", dup.Render())
	verbtest.Want(t, s.do(s.tyrant, "open", verb.Args{"title": "The Q3 revenue totals disagree with the ledger!", "duplicate_ok": true}), obs.OK)

	s.Clock.Advance(time.Hour)
	mine := s.do(s.tyrant, "list", verb.Args{"for": "me"})
	golden(t, "list_for_me", mine.Render())
	has(t, s.do(s.human, "list", verb.Args{"for": "me"}).Render(), "(0 of 0)")

	verbtest.Want(t, s.do(s.human, "comment", verb.Args{"id": "#issues/1", "body": "@tyrant is this the same as #issues/2?"}), obs.OK)
	verbtest.Want(t, s.do(s.tyrant, "change", verb.Args{"id": "1", "status": "in_progress"}), obs.OK)
	s.Clock.Advance(time.Minute)
	read := s.do(s.tyrant, "read", verb.Args{"id": "issues/1"})
	verbtest.Want(t, read, obs.OK)
	golden(t, "read", read.Render())

	closed := s.do(s.tyrant, "close", verb.Args{"id": "1", "note": "Fixed #general/q3: it is 41,900."})
	verbtest.Want(t, closed, obs.OK)
	golden(t, "close", closed.Render())
	puts := s.Store.Count(memstore.OpPut)
	again := s.do(s.tyrant, "close", verb.Args{"id": "1", "note": "again"})
	verbtest.Want(t, again, obs.OK)
	has(t, again.Render(), "already closed")
	if s.Store.Count(memstore.OpPut) != puts {
		t.Fatal("closing a closed issue uploaded the file")
	}

	plate := verbtest.Read(s.World, func(ctx context.Context, conn *sql.Conn) (string, error) {
		p, _, err := Plate(ctx, conn, workspace.Caller{ID: store.HumanID, Name: store.HumanName, Kind: store.KindHuman}, s.Clock.Now())
		return p, err
	})
	golden(t, "plate", plate)
}

// Both Tyrant and human can close and reopen any issue regardless of who
// opened it or who it is assigned to.
func TestBothPrincipalsCanCloseAndReopen(t *testing.T) {
	cases := []struct {
		name   string
		opener func(*scene) workspace.Credential
		closer func(*scene) workspace.Credential
		assign string
	}{
		{"tyrant closes own", func(s *scene) workspace.Credential { return s.tyrant }, func(s *scene) workspace.Credential { return s.tyrant }, ""},
		{"tyrant closes human issue", func(s *scene) workspace.Credential { return s.human }, func(s *scene) workspace.Credential { return s.tyrant }, "@human"},
		{"human closes tyrant issue", func(s *scene) workspace.Credential { return s.tyrant }, func(s *scene) workspace.Credential { return s.human }, "@tyrant"},
		{"human closes own", func(s *scene) workspace.Credential { return s.human }, func(s *scene) workspace.Credential { return s.human }, "me"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := newScene(t)
			args := verb.Args{"title": "Rotate the shared keys"}
			if c.assign != "" {
				args["assign"] = c.assign
			}
			verbtest.Want(t, s.do(c.opener(s), "open", args), obs.OK)
			verbtest.Want(t, s.do(c.closer(s), "close", verb.Args{"id": "1", "note": "done", "why": "the keys are rotated"}), obs.OK)
			verbtest.Want(t, s.do(c.closer(s), "change", verb.Args{"id": "1", "status": "open", "note": "not finished"}), obs.OK)
		})
	}
}

// The checks on what a change may say.
func TestGuards(t *testing.T) {
	s := newScene(t)
	verbtest.Want(t, s.do(s.tyrant, "open", verb.Args{"title": "Rotate the shared keys", "body": "Before Friday."}), obs.OK)
	verbtest.Want(t, s.do(s.tyrant, "open", verb.Args{"title": ""}), obs.BadRequest)
	verbtest.Want(t, s.do(s.tyrant, "open", verb.Args{"title": "two\nlines"}), obs.BadRequest)
	verbtest.Want(t, s.do(s.tyrant, "open", verb.Args{"title": "x", "labels": []any{"Not a label!"}}), obs.BadRequest)
	verbtest.Want(t, s.do(s.tyrant, "open", verb.Args{"title": "x", "assign": "@no-such-user"}), obs.NotFound)
	verbtest.Want(t, s.do(s.tyrant, "change", verb.Args{"id": "1", "status": "blocked"}), obs.BadRequest)
	verbtest.Want(t, s.do(s.tyrant, "change", verb.Args{"id": "1", "status": "done"}), obs.BadRequest)
	// Sending body without based_on is refused with the issue's current version in the fix.
	alone := s.do(s.tyrant, "change", verb.Args{"id": "1", "body": "new", "status": "in_progress"})
	verbtest.Want(t, alone, obs.BadRequest)
	has(t, alone.Render(), "#issues/1's text is at version 1; if that is the version you read, send based_on=1. Nothing was changed.",
		"issue op=change id=1 body=… based_on=1 status=in_progress")
	verbtest.Want(t, s.do(s.tyrant, "change", verb.Args{"id": "1"}), obs.BadRequest)
	verbtest.Want(t, s.do(s.tyrant, "read", verb.Args{"id": "9"}), obs.NotFound)
	verbtest.Want(t, s.do(s.tyrant, "read", verb.Args{"id": "x9"}), obs.BadRequest)

	verbtest.Want(t, s.do(s.human, "change", verb.Args{"id": "1", "body": "Before Thursday.", "based_on": 1}), obs.OK)
	verbtest.Want(t, s.do(s.tyrant, "change", verb.Args{"id": "1", "body": "Before Monday.", "based_on": 1}), obs.Conflict)
	same := s.do(s.tyrant, "change", verb.Args{"id": "1", "title": "Rotate the shared keys"})
	verbtest.Want(t, same, obs.OK)
	has(t, same.Render(), "already reads that way")
	has(t, s.do(s.tyrant, "read", verb.Args{"id": "1", "version": 1}).Render(), "Before Friday.", "version 1; the issue is now at version 2")

	// Assignment accepts @tyrant, @human, me, and none.
	verbtest.Want(t, s.do(s.tyrant, "change", verb.Args{"id": "1", "assign": "me"}), obs.OK)
	has(t, s.do(s.tyrant, "list", verb.Args{"for": "me"}).Render(), "#issues/1")
	verbtest.Want(t, s.do(s.tyrant, "change", verb.Args{"id": "1", "assign": "@human"}), obs.OK)
	has(t, s.do(s.human, "list", verb.Args{"for": "me"}).Render(), "#issues/1")
	verbtest.Want(t, s.do(s.human, "change", verb.Args{"id": "1", "assign": "none"}), obs.OK)
	has(t, s.do(s.tyrant, "list", verb.Args{"for": "none"}).Render(), "#issues/1")

	// issues/ and queues/ hold no notes.
	verbtest.Want(t, s.Do(s.A, s.tyrant, note.Verb, "write", verb.Args{"path": "issues/1", "body": "x"}), obs.BadRequest)
	verbtest.Want(t, s.Do(s.A, s.tyrant, note.Verb, "write", verb.Args{"path": "queues/a", "body": "x"}), obs.BadRequest)
}

// Every version of the text can be read back: a body change keeps the text
// it made, so a version between the first and the current one reads as it
// was.
func TestEveryVersionOfTheTextReadsBack(t *testing.T) {
	s := newScene(t)
	verbtest.Want(t, s.do(s.tyrant, "open", verb.Args{"title": "Rotate the shared keys", "body": "Before Friday."}), obs.OK)
	verbtest.Want(t, s.do(s.tyrant, "change", verb.Args{"id": "1", "body": "Before Thursday.", "based_on": 1}), obs.OK)
	verbtest.Want(t, s.do(s.tyrant, "change", verb.Args{"id": "1", "title": "Rotate every shared key"}), obs.OK)
	verbtest.Want(t, s.do(s.tyrant, "change", verb.Args{"id": "1", "body": "Before Wednesday.", "based_on": 3}), obs.OK)
	for v, want := range map[int][]string{
		1: {"title: Rotate the shared keys", "Before Friday."},
		2: {"title: Rotate the shared keys", "Before Thursday."},
		3: {"title: Rotate every shared key", "Before Thursday."},
		4: {"title: Rotate every shared key", "Before Wednesday."},
	} {
		has(t, s.do(s.human, "read", verb.Args{"id": "1", "version": v}).Render(), want...)
	}
	verbtest.Want(t, s.do(s.human, "read", verb.Args{"id": "1", "version": 5}), obs.NotFound)
}

// What a title resembled when it was opened stays on the issue: its read
// names those issues, each with its status now.
func TestAnIssueKeepsWhatItResembled(t *testing.T) {
	s := newScene(t)
	verbtest.Want(t, s.do(s.tyrant, "open", verb.Args{"title": "Q3 revenue totals disagree with the ledger"}), obs.OK)
	verbtest.Want(t, s.do(s.human, "open", verb.Args{"title": "Ledger totals for Q3 revenue look wrong", "duplicate_ok": true}), obs.OK)
	verbtest.Want(t, s.do(s.tyrant, "close", verb.Args{"id": "1", "note": "fixed"}), obs.OK)
	has(t, s.do(s.human, "read", verb.Args{"id": "2"}).Render(), "opened resembling #issues/1 (done)")
	hasNot(t, s.do(s.human, "read", verb.Args{"id": "1"}).Render(), "opened resembling")
}

// assignee= is accepted as an alias of assign=, and labels can be sent as
// JSON text, comma-separated text, or a list.
func TestOpenTakesAssigneeAndLabelsAsText(t *testing.T) {
	for _, args := range []verb.Args{
		{"title": "Phone cut off", "assignee": "@tyrant", "labels": `["data", "business-list"]`},
		{"title": "Phone cut off", "assign": "@tyrant", "labels": "data, business-list"},
		{"title": "Phone cut off", "assign": "@tyrant", "labels": []any{"data", "business-list"}},
	} {
		op, _ := Verb.Find("open")
		args.Unalias(op)
		w, err := op.Build(args)
		if err != nil || w.Run == nil {
			t.Fatalf("%v: %v", args, err)
		}
	}
	op, _ := Verb.Find("open")
	both := verb.Args{"title": "x", "assign": "@tyrant", "assignee": "@human"}
	both.Unalias(op)
	if u := both.Unknown(op.Args); len(u) != 1 || u[0] != "assignee" {
		t.Fatalf("assign and assignee both sent: unknown %v", u)
	}
}

// A closed issue comes onto the plate only for a caller with a stake in it:
// its opener, its assignee, or a caller that had acted on it before it was
// closed.
func TestPlateLeavesOutClosedIssuesThatOnlyNameYou(t *testing.T) {
	s := newScene(t)
	tyrantCaller := workspace.Caller{ID: store.TyrantID, Name: store.TyrantName, Kind: store.KindAgent}
	plate := func(c workspace.Caller) string {
		return verbtest.Read(s.World, func(ctx context.Context, conn *sql.Conn) (string, error) {
			p, _, err := Plate(ctx, conn, c, s.Clock.Now())
			return p, err
		})
	}
	// An active issue that names Tyrant before Tyrant has looked at any
	// shows under "new to you:", without repeating "· new to you".
	verbtest.Want(t, s.do(s.human, "open", verb.Args{"title": "Check the welcome note", "body": "@tyrant please look."}), obs.OK)
	fresh := plate(tyrantCaller)
	has(t, fresh, "#issues/1", "names you", "  new to you:\n    #issues/1")
	hasNot(t, fresh, "since you last looked", "· new to you")

	// Close #1 (Tyrant never acted on it): it drops off Tyrant's plate.
	verbtest.Want(t, s.do(s.human, "close", verb.Args{"id": "1", "as": "done", "note": "done"}), obs.OK)
	hasNot(t, plate(tyrantCaller), "#issues/1")

	// Open #2 and #3 naming @tyrant; Tyrant comments on #2 only; human closes both.
	verbtest.Want(t, s.do(s.human, "open", verb.Args{"title": "Rotate the shared keys", "body": "@tyrant may know."}), obs.OK)
	verbtest.Want(t, s.do(s.human, "open", verb.Args{"title": "Archive the old invoices", "body": "@tyrant may know."}), obs.OK)
	verbtest.Want(t, s.do(s.tyrant, "comment", verb.Args{"id": "2", "body": "Checking."}), obs.OK)
	s.Clock.Advance(time.Minute)
	verbtest.Want(t, s.do(s.human, "close", verb.Args{"id": "2", "as": "dropped", "note": "duplicate"}), obs.OK)
	verbtest.Want(t, s.do(s.human, "close", verb.Args{"id": "3", "as": "done", "note": "done"}), obs.OK)
	got := plate(tyrantCaller)
	has(t, got, "#issues/2   the human closed it as dropped")
	hasNot(t, got, "#issues/3")

	// Another active issue naming Tyrant joins #2 under "since you last looked:".
	verbtest.Want(t, s.do(s.human, "open", verb.Args{"title": "Count the cash drawer", "body": "@tyrant please count."}), obs.OK)
	has(t, plate(tyrantCaller), "  since you last looked:", `"Count the cash drawer" · new to you`)
	calls := verbtest.Read(s.World, func(ctx context.Context, conn *sql.Conn) (string, error) {
		_, cs, err := Plate(ctx, conn, tyrantCaller, s.Clock.Now())
		return fmt.Sprint(len(cs)), err
	})
	if calls != "1" {
		t.Errorf("plate suggests %s calls, want one read for two issues", calls)
	}
}

// A caller is told how many issues are active and unassigned, with the
// calls that list them, whether or not any is assigned to it or names it.
func TestPlateCountsActiveIssues(t *testing.T) {
	s := newScene(t)
	tyrantCaller := workspace.Caller{ID: store.TyrantID, Name: store.TyrantName, Kind: store.KindAgent}
	plate := func(c workspace.Caller) string {
		return verbtest.Read(s.World, func(ctx context.Context, conn *sql.Conn) (string, error) {
			p, _, err := Plate(ctx, conn, c, s.Clock.Now())
			return p, err
		})
	}
	if p := plate(tyrantCaller); p != "" {
		t.Errorf("with no issues the plate is %q, want none", p)
	}
	verbtest.Want(t, s.do(s.human, "open", verb.Args{"title": "Rotate the shared keys", "body": "Due this week.", "assign": "@human"}), obs.OK)
	verbtest.Want(t, s.do(s.human, "open", verb.Args{"title": "Archive the old invoices", "body": "Before the audit."}), obs.OK)
	verbtest.Want(t, s.do(s.human, "open", verb.Args{"title": "Count the cash drawer", "body": "Weekly."}), obs.OK)
	verbtest.Want(t, s.do(s.human, "close", verb.Args{"id": "3", "note": "counted"}), obs.OK)
	got := plate(tyrantCaller)
	has(t, got, "Issues: 2 active issues · issue op=list · 1 unassigned · issue op=list for=none")
	hasNot(t, got, "assigned to you", "#issues/", "Your plate")
}
