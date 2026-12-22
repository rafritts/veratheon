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

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/note"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb/verbtest"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/storage/memstore"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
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
	human, lib, cos, fin, sales, ops, guest, support workspace.Credential
}

const humanID = "00000000-0000-4000-8000-0000000000aa"

func newScene(t *testing.T) *scene {
	w := verbtest.New(t)
	s := &scene{World: w,
		lib:     w.Redeem("keeper", store.KindBot, store.RankLibrarian),
		cos:     w.Redeem("chief", store.KindBot, store.RankChiefOfStaff),
		fin:     w.Redeem("fin-bot", store.KindBot, store.RankWorking),
		sales:   w.Redeem("sales-bot", store.KindBot, store.RankWorking),
		ops:     w.Redeem("ops-bot", store.KindBot, store.RankWorking),
		guest:   w.Redeem("visitor-x", store.KindGuest, store.RankNone),
		human:   workspace.Credential{HumanID: humanID},
		support: workspace.Credential{Support: "staff@veratheon"},
	}
	w.Setup(func(ctx context.Context, conn *sql.Conn, now time.Time) error {
		if err := store.InsertGroup(ctx, conn, "finance", "money", now); err != nil {
			return err
		}
		return store.AddMember(ctx, conn, "finance", "p_fin-bot", now)
	})
	verbtest.Want(t, s.Do(s.A, s.fin, note.Verb, "write", verb.Args{"path": "general/q3", "body": "# Q3\n\nThe figure is 41,200.\n"}), obs.OK)
	verbtest.Want(t, s.Do(s.A, s.human, note.Verb, "write", verb.Args{"path": "general/welcome", "body": "hello\n"}), obs.OK)
	return s
}

func (s *scene) do(cred workspace.Credential, op string, args verb.Args) answer.Answer {
	s.T.Helper()
	return s.Do(s.A, cred, Verb, op, args)
}

// via is what the trail says allowed the last issue call that changed
// something.
func (s *scene) via(op string) string {
	return verbtest.Read(s.World, func(ctx context.Context, conn *sql.Conn) (string, error) {
		var v string
		err := conn.QueryRowContext(ctx, `SELECT coalesce(via, '') FROM v_log WHERE verb = 'issue' AND op = ? AND outcome = 'ok' ORDER BY id DESC LIMIT 1`, op).Scan(&v)
		return v, err
	})
}

// A bot opens an issue for another; a near repeat and a word-for-word
// repeat are refused before anything is written unless duplicate_ok, and a
// dry run says the same; the
// assignee sees it on its list and briefing plate, reads it, and closes
// it; a bot with no standing is refused the close.
func TestAnIssueFromOpenToClose(t *testing.T) {
	s := newScene(t)
	opened := s.do(s.sales, "open", verb.Args{"title": "Q3 revenue totals disagree with the ledger",
		"body": "The figure in #general/q3 is 41,200; the ledger says 41,900. @fin-bot please check.", "assign": "@finance", "labels": []any{"finance", "Bug"}})
	verbtest.Want(t, opened, obs.OK)
	golden(t, "open", opened.Render())

	s.Clock.Advance(time.Minute)
	near := s.do(s.ops, "open", verb.Args{"title": "Ledger totals for Q3 revenue look wrong"})
	verbtest.Want(t, near, obs.LikelyDuplicate)
	golden(t, "open_duplicate_near_refused", near.Render())
	if dry := s.do(s.ops, "open", verb.Args{"title": "Ledger totals for Q3 revenue look wrong", "dry_run": true}); dry.Render() != near.Render() {
		t.Errorf("dry run answers otherwise:\n%s", dry.Render())
	}
	near = s.do(s.ops, "open", verb.Args{"title": "Ledger totals for Q3 revenue look wrong", "duplicate_ok": true})
	verbtest.Want(t, near, obs.OK)
	golden(t, "open_duplicate_ok", near.Render())

	dup := s.do(s.ops, "open", verb.Args{"title": "The Q3 revenue totals disagree with the ledger!"})
	verbtest.Want(t, dup, obs.LikelyDuplicate)
	golden(t, "open_duplicate_refused", dup.Render())
	verbtest.Want(t, s.do(s.ops, "open", verb.Args{"title": "The Q3 revenue totals disagree with the ledger!", "duplicate_ok": true}), obs.OK)

	s.Clock.Advance(time.Hour)
	mine := s.do(s.fin, "list", verb.Args{"for": "me"})
	golden(t, "list_for_me", mine.Render())
	has(t, s.do(s.sales, "list", verb.Args{"for": "me"}).Render(), "(0 of 0)")

	verbtest.Want(t, s.do(s.ops, "comment", verb.Args{"id": "#issues/1", "body": "@sales-bot is this the same as #issues/2?"}), obs.OK)
	verbtest.Want(t, s.do(s.fin, "change", verb.Args{"id": "1", "status": "in_progress"}), obs.OK)
	s.Clock.Advance(time.Minute)
	read := s.do(s.fin, "read", verb.Args{"id": "issues/1"})
	verbtest.Want(t, read, obs.OK)
	golden(t, "read", read.Render())

	refused := s.do(s.ops, "close", verb.Args{"id": "1", "note": "not needed"})
	verbtest.Want(t, refused, obs.NoManageGrant)
	golden(t, "close_refused", refused.Render())

	closed := s.do(s.fin, "close", verb.Args{"id": "1", "note": "Fixed #general/q3: it is 41,900."})
	verbtest.Want(t, closed, obs.OK)
	golden(t, "close", closed.Render())
	if v := s.via("close"); !strings.Contains(v, "assignee") {
		t.Errorf("via = %q, want assignee", v)
	}
	puts := s.Store.Count(memstore.OpPut)
	again := s.do(s.fin, "close", verb.Args{"id": "1", "note": "again"})
	verbtest.Want(t, again, obs.OK)
	has(t, again.Render(), "already closed")
	if s.Store.Count(memstore.OpPut) != puts {
		t.Fatal("closing a closed issue uploaded the file")
	}

	plate := verbtest.Read(s.World, func(ctx context.Context, conn *sql.Conn) (string, error) {
		p, _, err := Plate(ctx, conn, workspace.Caller{ID: "p_sales-bot", Name: "sales-bot", Kind: store.KindBot, Rank: store.RankWorking, Groups: []string{"everyone"}}, s.Clock.Now())
		return p, err
	})
	golden(t, "plate", plate)
}

// Who may close: the opener, the assignee or a member of the assigned
// group, manage on issues/, the librarian and the human (not overrides),
// the Chief of Staff (an override); nobody else. The trail's via says
// which.
func TestStandingToClose(t *testing.T) {
	cases := []struct {
		name   string
		who    func(*scene) workspace.Credential
		assign string
		grant  bool // ops-bot holds manage on issues/
		code   obs.Code
		via    string
	}{
		{"opener", func(s *scene) workspace.Credential { return s.sales }, "", false, obs.OK, "opener"},
		{"assignee", func(s *scene) workspace.Credential { return s.ops }, "@ops-bot", false, obs.OK, "assignee"},
		{"group member", func(s *scene) workspace.Credential { return s.fin }, "@finance", false, obs.OK, "assignee"},
		{"manage Grant", func(s *scene) workspace.Credential { return s.ops }, "", true, obs.OK, "grant:"},
		{"librarian", func(s *scene) workspace.Credential { return s.lib }, "", false, obs.OK, "librarian"},
		{"human", func(s *scene) workspace.Credential { return s.human }, "", false, obs.OK, "human"},
		{"Chief of Staff", func(s *scene) workspace.Credential { return s.cos }, "", false, obs.OK, "rank"},
		{"other bot", func(s *scene) workspace.Credential { return s.ops }, "@fin-bot", false, obs.NoManageGrant, ""},
		{"guest", func(s *scene) workspace.Credential { return s.guest }, "", false, obs.NoReadGrant, ""},
		{"support", func(s *scene) workspace.Credential { return s.support }, "", false, obs.NotForSupport, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := newScene(t)
			args := verb.Args{"title": "Rotate the shared keys"}
			if c.assign != "" {
				args["assign"] = c.assign
			}
			verbtest.Want(t, s.do(s.sales, "open", args), obs.OK)
			if c.grant {
				s.Setup(func(ctx context.Context, conn *sql.Conn, now time.Time) error {
					return store.InsertGrant(ctx, conn, store.Grant{PrincipalID: "p_ops-bot", Level: "manage", OnKind: "folder", Target: store.FolderIssue, MadeAt: now})
				})
			}
			a := s.do(c.who(s), "close", verb.Args{"id": "1", "note": "done", "why": "the keys are rotated"})
			verbtest.Want(t, a, c.code)
			if c.code != obs.OK {
				return
			}
			if v := s.via("close"); !strings.Contains(v, c.via) {
				t.Errorf("via = %q, want %s in it", v, c.via)
			}
			override := strings.Contains(a.Render(), "override")
			if override != (c.name == "Chief of Staff") {
				t.Errorf("override shown = %v:\n%s", override, a.Render())
			}
			// Reopening needs the same standing.
			verbtest.Want(t, s.do(c.who(s), "change", verb.Args{"id": "1", "status": "open", "note": "not finished"}), obs.OK)
		})
	}
}

// The checks on what a change may say, and on who may make it.
func TestGuards(t *testing.T) {
	s := newScene(t)
	verbtest.Want(t, s.do(s.sales, "open", verb.Args{"title": "Rotate the shared keys", "body": "Before Friday."}), obs.OK)
	verbtest.Want(t, s.do(s.sales, "open", verb.Args{"title": ""}), obs.BadRequest)
	verbtest.Want(t, s.do(s.sales, "open", verb.Args{"title": "two\nlines"}), obs.BadRequest)
	verbtest.Want(t, s.do(s.sales, "open", verb.Args{"title": "x", "labels": []any{"Not a label!"}}), obs.BadRequest)
	verbtest.Want(t, s.do(s.sales, "open", verb.Args{"title": "x", "assign": "@no-such-bot"}), obs.NotFound)
	verbtest.Want(t, s.do(s.sales, "change", verb.Args{"id": "1", "status": "blocked"}), obs.BadRequest)
	verbtest.Want(t, s.do(s.sales, "change", verb.Args{"id": "1", "status": "done"}), obs.BadRequest)
	// A bot sent body without based_on and was refused with no version to
	// send; the fix carries the issue's.
	alone := s.do(s.sales, "change", verb.Args{"id": "1", "body": "new", "status": "in_progress"})
	verbtest.Want(t, alone, obs.BadRequest)
	has(t, alone.Render(), "#issues/1's text is at version 1; if that is the version you read, send based_on=1. Nothing was changed.",
		"issue op=change id=1 body=… based_on=1 status=in_progress")
	verbtest.Want(t, s.do(s.sales, "change", verb.Args{"id": "1"}), obs.BadRequest)
	verbtest.Want(t, s.do(s.sales, "read", verb.Args{"id": "9"}), obs.NotFound)
	verbtest.Want(t, s.do(s.sales, "read", verb.Args{"id": "x9"}), obs.BadRequest)

	verbtest.Want(t, s.do(s.fin, "change", verb.Args{"id": "1", "body": "Before Thursday.", "based_on": 1}), obs.OK)
	verbtest.Want(t, s.do(s.ops, "change", verb.Args{"id": "1", "body": "Before Monday.", "based_on": 1}), obs.Conflict)
	same := s.do(s.ops, "change", verb.Args{"id": "1", "title": "Rotate the shared keys"})
	verbtest.Want(t, same, obs.OK)
	has(t, same.Render(), "already reads that way")
	has(t, s.do(s.ops, "read", verb.Args{"id": "1", "version": 1}).Render(), "Before Friday.", "version 1; the issue is now at version 2")

	verbtest.Want(t, s.do(s.guest, "list", nil), obs.NoReadGrant)
	verbtest.Want(t, s.do(s.guest, "open", verb.Args{"title": "Let me in"}), obs.NoWriteGrant)
	verbtest.Want(t, s.do(s.support, "list", nil), obs.OK)
	verbtest.Want(t, s.do(s.support, "comment", verb.Args{"id": "1", "body": "hi", "why": "checking"}), obs.NotForSupport)

	// issues/ holds no notes.
	verbtest.Want(t, s.Do(s.A, s.sales, note.Verb, "write", verb.Args{"path": "issues/1", "body": "x"}), obs.BadRequest)
	verbtest.Want(t, s.Do(s.A, s.sales, note.Verb, "write", verb.Args{"path": "queues/a", "body": "x"}), obs.BadRequest)
}

// Read lets a bot comment: a bot with read on issues/ and no write
// comments but cannot open.
func TestReadIsEnoughToComment(t *testing.T) {
	s := newScene(t)
	verbtest.Want(t, s.do(s.sales, "open", verb.Args{"title": "Rotate the shared keys"}), obs.OK)
	s.Setup(func(ctx context.Context, conn *sql.Conn, now time.Time) error {
		return store.InsertGrant(ctx, conn, store.Grant{PrincipalID: "p_visitor-x", Level: "read", OnKind: "area", Target: store.AreaIssues, MadeAt: now})
	})
	verbtest.Want(t, s.do(s.guest, "comment", verb.Args{"id": "1", "body": "Seen."}), obs.OK)
	verbtest.Want(t, s.do(s.guest, "open", verb.Args{"title": "Another"}), obs.NoWriteGrant)
}

// Every version of the text can be read back: a body change keeps the text
// it made, so a version between the first and the current one reads as it
// was.
func TestEveryVersionOfTheTextReadsBack(t *testing.T) {
	s := newScene(t)
	verbtest.Want(t, s.do(s.sales, "open", verb.Args{"title": "Rotate the shared keys", "body": "Before Friday."}), obs.OK)
	verbtest.Want(t, s.do(s.sales, "change", verb.Args{"id": "1", "body": "Before Thursday.", "based_on": 1}), obs.OK)
	verbtest.Want(t, s.do(s.sales, "change", verb.Args{"id": "1", "title": "Rotate every shared key"}), obs.OK)
	verbtest.Want(t, s.do(s.sales, "change", verb.Args{"id": "1", "body": "Before Wednesday.", "based_on": 3}), obs.OK)
	for v, want := range map[int][]string{
		1: {"title: Rotate the shared keys", "Before Friday."},
		2: {"title: Rotate the shared keys", "Before Thursday."},
		3: {"title: Rotate every shared key", "Before Thursday."},
		4: {"title: Rotate every shared key", "Before Wednesday."},
	} {
		has(t, s.do(s.ops, "read", verb.Args{"id": "1", "version": v}).Render(), want...)
	}
	verbtest.Want(t, s.do(s.ops, "read", verb.Args{"id": "1", "version": 5}), obs.NotFound)
}

// What a title resembled when it was opened stays on the issue: its read
// names those issues, each with its status now.
func TestAnIssueKeepsWhatItResembled(t *testing.T) {
	s := newScene(t)
	verbtest.Want(t, s.do(s.sales, "open", verb.Args{"title": "Q3 revenue totals disagree with the ledger"}), obs.OK)
	verbtest.Want(t, s.do(s.ops, "open", verb.Args{"title": "Ledger totals for Q3 revenue look wrong", "duplicate_ok": true}), obs.OK)
	verbtest.Want(t, s.do(s.sales, "close", verb.Args{"id": "1", "note": "fixed"}), obs.OK)
	has(t, s.do(s.ops, "read", verb.Args{"id": "2"}).Render(), "opened resembling #issues/1 (done)")
	hasNot(t, s.do(s.ops, "read", verb.Args{"id": "1"}).Render(), "opened resembling")
}

// A bot sent assignee= and was refused; another sent labels
// as JSON text. Both are taken: assignee is an alias of assign, which the
// door renames before Build.
func TestOpenTakesAssigneeAndLabelsAsText(t *testing.T) {
	for _, args := range []verb.Args{
		{"title": "Phone cut off", "assignee": "@ops", "labels": `["data", "business-list"]`},
		{"title": "Phone cut off", "assign": "@ops", "labels": "data, business-list"},
		{"title": "Phone cut off", "assign": "@ops", "labels": []any{"data", "business-list"}},
	} {
		op, _ := Verb.Find("open")
		args.Unalias(op)
		w, err := op.Build(args)
		if err != nil || w.Run == nil {
			t.Fatalf("%v: %v", args, err)
		}
	}
	op, _ := Verb.Find("open")
	both := verb.Args{"title": "x", "assign": "@ops", "assignee": "@sales"}
	both.Unalias(op)
	if u := both.Unknown(op.Args); len(u) != 1 || u[0] != "assignee" {
		t.Fatalf("assign and assignee both sent: unknown %v", u)
	}
}

// A dropped issue that only named a bot once showed on its plate
// as "names you · new to you". A closed issue comes onto the plate only
// for a bot with a stake in it: its opener, its assignee, or a bot that
// had acted on it before it was closed.
func TestPlateLeavesOutClosedIssuesThatOnlyNameYou(t *testing.T) {
	s := newScene(t)
	verbtest.Want(t, s.do(s.ops, "open", verb.Args{"title": "Rotate the shared keys", "body": "@sales-bot and @fin-bot may know."}), obs.OK)
	verbtest.Want(t, s.do(s.ops, "open", verb.Args{"title": "Archive the old invoices", "body": "@sales-bot may know."}), obs.OK)
	verbtest.Want(t, s.do(s.fin, "comment", verb.Args{"id": "1", "body": "Not me."}), obs.OK)
	s.Clock.Advance(time.Minute)
	verbtest.Want(t, s.do(s.ops, "close", verb.Args{"id": "1", "as": "dropped", "note": "duplicate"}), obs.OK)
	verbtest.Want(t, s.do(s.ops, "close", verb.Args{"id": "2", "as": "done", "note": "done"}), obs.OK)
	plate := func(id, name string, groups ...string) string {
		return verbtest.Read(s.World, func(ctx context.Context, conn *sql.Conn) (string, error) {
			p, _, err := Plate(ctx, conn, workspace.Caller{ID: id, Name: name, Kind: store.KindBot, Rank: store.RankWorking, Groups: groups}, s.Clock.Now())
			return p, err
		})
	}
	hasNot(t, plate("p_sales-bot", "sales-bot", "everyone"), "#issues/1", "#issues/2")
	fin := plate("p_fin-bot", "fin-bot", "everyone", "finance")
	has(t, fin, "#issues/1   ops-bot closed it as dropped")
	hasNot(t, fin, "#issues/2")
	// An issue still active that names a bot stays on its plate.
	verbtest.Want(t, s.do(s.ops, "open", verb.Args{"title": "Check the welcome note", "body": "@sales-bot please look."}), obs.OK)
	sales := plate("p_sales-bot", "sales-bot", "everyone")
	has(t, sales, "#issues/3", "names you")
	// It has looked at none of them: the heading says so, not "since you
	// last looked", and no line repeats it.
	has(t, sales, "  new to you:\n    #issues/3")
	hasNot(t, sales, "since you last looked", "· new to you")
	verbtest.Want(t, s.do(s.ops, "open", verb.Args{"title": "Count the cash drawer", "body": "@fin-bot please count."}), obs.OK)
	has(t, plate("p_fin-bot", "fin-bot", "everyone", "finance"), "  since you last looked:", `"Count the cash drawer" · new to you`)
	calls := verbtest.Read(s.World, func(ctx context.Context, conn *sql.Conn) (string, error) {
		_, cs, err := Plate(ctx, conn, workspace.Caller{ID: "p_fin-bot", Name: "fin-bot", Kind: store.KindBot, Rank: store.RankWorking, Groups: []string{"everyone", "finance"}}, s.Clock.Now())
		return fmt.Sprint(len(cs)), err
	})
	if calls != "1" {
		t.Errorf("plate suggests %s calls, want one read for two issues", calls)
	}
}

// Two bots each wrote a whole issue and learned only from
// the likely_duplicate refusal that it was already reported. A bot that
// may read issues is told how many are active, with the call that lists
// them, whether or not any is assigned to it or names it.
func TestPlateCountsActiveIssues(t *testing.T) {
	s := newScene(t)
	plate := func(id, name string, rank store.Rank, groups ...string) string {
		return verbtest.Read(s.World, func(ctx context.Context, conn *sql.Conn) (string, error) {
			p, _, err := Plate(ctx, conn, workspace.Caller{ID: id, Name: name, Kind: store.KindBot, Rank: rank, Groups: groups}, s.Clock.Now())
			return p, err
		})
	}
	if p := plate("p_sales-bot", "sales-bot", store.RankWorking, "everyone"); p != "" {
		t.Errorf("with no issues the plate is %q, want none", p)
	}
	verbtest.Want(t, s.do(s.ops, "open", verb.Args{"title": "Rotate the shared keys", "body": "Due this week.", "assign": "@ops-bot"}), obs.OK)
	verbtest.Want(t, s.do(s.ops, "open", verb.Args{"title": "Archive the old invoices", "body": "Before the audit."}), obs.OK)
	verbtest.Want(t, s.do(s.ops, "open", verb.Args{"title": "Count the cash drawer", "body": "Weekly."}), obs.OK)
	verbtest.Want(t, s.do(s.ops, "close", verb.Args{"id": "3", "note": "counted"}), obs.OK)
	sales := plate("p_sales-bot", "sales-bot", store.RankWorking, "everyone")
	// Alone, the count is not the bot's plate: a sweeper read "Your plate
	// (issues): 5 active issues" as five of its own.
	has(t, sales, "Issues: 2 active issues · issue op=list · 1 unassigned · issue op=list for=none")
	hasNot(t, sales, "assigned to you", "#issues/", "Your plate")
	// A librarian that writes issues by rank alone sees the count, not the
	// unassigned ones, as before.
	lib := plate("p_keeper", "keeper", store.RankLibrarian)
	has(t, lib, "2 active issues · issue op=list")
	hasNot(t, lib, "unassigned")
}
