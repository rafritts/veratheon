package note

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb/verbtest"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
)

func TestRemoveHidesANoteAndRestoreBringsItBack(t *testing.T) {
	e := newRulesEnv(t)
	e.ok(e.sales, "write", verb.Args{"path": "general/a", "body": "# A\nkeep me\n"})
	e.ok(e.finance, "write", verb.Args{"path": "general/b", "body": "see #general/a\n"})

	verbtest.Want(t, e.do(e.sales, "remove", verb.Args{"path": "general/a", "based_on": 1}), obs.NoManageGrant)
	stale := e.do(e.librarian, "remove", verb.Args{"path": "general/a", "based_on": 1, "dry_run": true})
	verbtest.Want(t, stale, obs.OK)
	e.ok(e.sales, "edit", verb.Args{"path": "general/a", "edits": edits("keep me", "keep me, please")})
	e.Clock.Advance(time.Minute)
	stale = e.do(e.librarian, "remove", verb.Args{"path": "general/a", "based_on": 1})
	verbtest.Want(t, stale, obs.Conflict)
	has(t, stale.Render(), "You read version 1, but the note is now at version 2: version 2 by sales-bot, 1 minute ago changed it since. Nothing was removed",
		"fix:     note op=diff path=general/a from=1 to=2")

	a := e.ok(e.librarian, "remove", verb.Args{"path": "general/a", "based_on": 2, "why": "superseded by general/b"})
	text := a.Render()
	golden(t, "note_remove", text)
	has(t, text, "did:        note remove  general/a  (version 3)",
		"changed:    removed · hidden from reads, lists and references; every version is kept",
		"Rules: none checked: a removal stores nothing new",
		"references to it: 1 note refers to #general/a (general/b); it now names nothing",
		"undo:       note op=undo path=general/a")
	verbtest.Want(t, e.do(e.sales, "read", verb.Args{"path": "general/a"}), obs.NotFound)
	hasNot(t, e.ok(e.sales, "list", verb.Args{"folder": "general"}).Render(), "general/a ")
	has(t, e.ok(e.sales, "history", verb.Args{"path": "general/a"}).Render(),
		"history of general/a (removed): versions 3–1 of 3", "librarian-bot · removed · why: \"superseded by general/b\"")

	verbtest.Want(t, e.do(e.sales, "restore", verb.Args{"path": "general/a", "version": 2}), obs.NoManageGrant)
	back := e.ok(e.librarian, "restore", verb.Args{"path": "general/a", "version": 2})
	has(t, back.Render(), "did:        note restore  general/a  (version 4)", "brought back the removed note, as version 2 read")
	if n := e.note("general/a"); n.Body != "# A\nkeep me, please\n" || n.Version != 4 {
		t.Fatalf("%+v", n)
	}
}

func TestUndoOfACreateRemovesTheNote(t *testing.T) {
	e := newRulesEnv(t)
	mine := e.ok(e.sales, "write", verb.Args{"path": "general/c", "body": "oops"})
	has(t, mine.Render(), "undo:       note op=undo path=general/c")
	u := e.ok(e.sales, "undo", verb.Args{"path": "general/c"})
	has(t, u.Render(), "did:        note undo  general/c  (version 2)", "took back version 1 (created by you just now)")
	if e.exists("general/c") {
		t.Fatal("taking back a creation removes the note")
	}
	// One undo shape after every change, a creation by a holder of manage
	// included: a bot was offered op=remove after a create and op=undo after
	// an append, with nothing saying why.
	lib := e.ok(e.librarian, "write", verb.Args{"path": "general/d", "body": "x"})
	has(t, lib.Render(), "undo:       note op=undo path=general/d")
	e.ok(e.librarian, "undo", verb.Args{"path": "general/d"})
	if e.exists("general/d") {
		t.Fatal("the librarian's undo of its creation did not remove the note")
	}
}

func TestMoveReportsWhatReferredToTheOldPath(t *testing.T) {
	e := newRulesEnv(t)
	e.Setup(func(ctx context.Context, conn *sql.Conn, now time.Time) error {
		return store.SetCustodian(ctx, conn, "folder", "general/reports/", "p_finance-bot", now)
	})
	e.ok(e.finance, "write", verb.Args{"path": "general/reports/a", "body": "# A\n"})
	e.ok(e.sales, "write", verb.Args{"path": "general/x", "body": "see #general/reports/a and #general/reports/a L1\n"})
	e.ok(e.sales, "write", verb.Args{"path": "general/taken", "body": "x"})

	verbtest.Want(t, e.do(e.sales, "move", verb.Args{"path": "general/reports/a", "to": "general/y", "based_on": 1}), obs.NoManageGrant)
	verbtest.Want(t, e.do(e.finance, "move", verb.Args{"path": "general/reports/a", "to": "home/sales-bot/a", "based_on": 1}), obs.NoWriteGrant)
	taken := e.do(e.finance, "move", verb.Args{"path": "general/reports/a", "to": "general/taken", "based_on": 1})
	verbtest.Want(t, taken, obs.Conflict)
	has(t, taken.Render(), "A note already exists at general/taken (version 1, last changed by sales-bot just now).")
	verbtest.Want(t, e.do(e.finance, "move", verb.Args{"path": "general/reports/a", "to": "general/b", "based_on": 9}), obs.NotFound)

	e.Clock.Advance(2 * time.Minute)
	a := e.ok(e.finance, "move", verb.Args{"path": "general/reports/a", "to": "general/reports/archive/a", "based_on": 1})
	text := a.Render()
	golden(t, "note_move", text)
	has(t, text, "did:        note move  general/reports/archive/a  (version 2)",
		"changed:    moved from general/reports/a to general/reports/archive/a · text unchanged",
		"references to the old path: 1 note rewritten to #general/reports/archive/a (general/x)",
		"undo:       note op=undo path=general/reports/archive/a")
	x := e.note("general/x")
	if e.exists("general/reports/a") || x.Version != 2 || x.Body != "see #general/reports/archive/a and #general/reports/archive/a L1\n" {
		t.Fatalf("the note moved and the referring note was rewritten: %+v", x)
	}
	v := verbtest.Read(e.World, func(ctx context.Context, conn *sql.Conn) (store.Note, error) {
		return store.NoteVersion(ctx, conn, x.ID, 2)
	})
	if v.Author != "p_finance-bot" || v.Event != store.EventEdit || v.Why != "#general/reports/a moved to #general/reports/archive/a; references rewritten by Veratheon" {
		t.Fatalf("the rewrite is attributed to the mover with a why: %+v", v)
	}
	back := e.ok(e.finance, "undo", verb.Args{"path": "general/reports/archive/a"})
	has(t, back.Render(), "took back version 2 (moved by you just now) · moved back from general/reports/archive/a to general/reports/a",
		"references to the old path: 1 note rewritten to #general/reports/a (general/x)")
	if !e.exists("general/reports/a") || e.note("general/x").Body != "see #general/reports/a and #general/reports/a L1\n" {
		t.Fatal("undo moves it back and the references follow")
	}
}

func TestUndoTakesBackOnlyYourOwnLastChange(t *testing.T) {
	e := newRulesEnv(t)
	other := e.Redeem("ops-bot", store.KindBot, store.RankWorking)
	e.ok(e.sales, "write", verb.Args{"path": "general/m", "body": "one\ntwo\n"})
	e.ok(e.sales, "edit", verb.Args{"path": "general/m", "edits": edits("two", "two, by sales")})
	e.Clock.Advance(time.Minute)
	e.ok(e.finance, "edit", verb.Args{"path": "general/m", "edits": edits("one", "one, by finance")})
	e.Clock.Advance(time.Minute)

	stale := e.do(e.sales, "undo", verb.Args{"path": "general/m"})
	verbtest.Want(t, stale, obs.Conflict)
	golden(t, "note_undo_stale", stale.Render())
	has(t, stale.Render(), "Your last change to general/m was version 2, but version 3 by finance-bot, 1 minute ago changed it since.",
		"fix:     note op=restore path=general/m version=1", "note op=diff path=general/m from=2 to=3")

	none := e.do(other, "undo", verb.Args{"path": "general/m"})
	verbtest.Want(t, none, obs.NotFound)
	has(t, none.Render(), "You have made no change to general/m")

	mine := e.ok(e.finance, "undo", verb.Args{"path": "general/m"})
	has(t, mine.Render(), "did:        note undo  general/m  (version 4)", "took back version 3 (edited by you 1 minute ago)")
	if e.note("general/m").Body != "one\ntwo, by sales\n" {
		t.Fatal(e.note("general/m").Body)
	}
	lib := e.ok(e.librarian, "undo", verb.Args{"path": "general/m"})
	has(t, lib.Render(), "did:        note undo  general/m  (version 5)", "took back version 4 (undo by finance-bot just now)")
	if e.note("general/m").Body != "one, by finance\ntwo, by sales\n" {
		t.Fatal(e.note("general/m").Body)
	}
}

func TestHistoryAndDiffStayWithinBudget(t *testing.T) {
	e := newRulesEnv(t)
	body := ""
	for i := 1; i <= 25; i++ {
		body += fmt.Sprintf("line %d\n", i)
		args := verb.Args{"path": "general/log", "body": body, "why": fmt.Sprintf("entry %d", i)}
		if i > 1 {
			args["based_on"] = i - 1
		}
		e.ok(e.sales, "write", args)
		e.Clock.Advance(time.Minute)
	}
	h := e.ok(e.finance, "history", verb.Args{"path": "general/log"}).Render()
	has(t, h, "history of general/log: versions 25–6 of 25, newest first",
		"v25 · 2026-11-26 09:24 UTC (1 minute ago) · sales-bot · written · 1 line added, 0 removed · why: \"entry 25\"",
		"5 older versions not shown", "next:   note op=history path=general/log from=5")
	hasNot(t, h, "v5 ")
	older := e.ok(e.finance, "history", verb.Args{"path": "general/log", "from": 5}).Render()
	has(t, older, "versions 5–1 of 25", "v1 · 2026-11-26 09:00 UTC (25 minutes ago) · sales-bot · created, 1 line · why: \"entry 1\"")

	small := newRulesEnv(t)
	small.ok(small.sales, "write", verb.Args{"path": "general/a", "body": "# A\none\n"})
	small.ok(small.finance, "edit", verb.Args{"path": "general/a", "edits": edits("one", "one\ntwo"), "why": "add two"})
	small.ok(small.librarian, "move", verb.Args{"path": "general/a", "to": "general/b", "based_on": 2})
	small.ok(small.librarian, "remove", verb.Args{"path": "general/b", "based_on": 3})
	small.ok(small.librarian, "restore", verb.Args{"path": "general/b", "version": 1})
	golden(t, "note_history", small.ok(small.sales, "history", verb.Args{"path": "general/b"}).Render())
	golden(t, "note_diff", small.ok(small.sales, "diff", verb.Args{"path": "general/b", "from": 1, "to": 3}).Render())

	long := ""
	for i := 0; i < 400; i++ {
		long += fmt.Sprintf("row %d %s\n", i, strings.Repeat("x", 60))
	}
	e.ok(e.sales, "write", verb.Args{"path": "general/big", "body": long})
	e.ok(e.sales, "write", verb.Args{"path": "general/big", "based_on": 1, "body": strings.ReplaceAll(long, "x", "y")})
	d := e.ok(e.sales, "diff", verb.Args{"path": "general/big"}).Render()
	has(t, d, "400 lines added, 400 removed", "showing first ", " lines of 801 of the difference")
	if e.do(e.sales, "diff", verb.Args{"path": "general/big", "to": 3}).Code() != obs.NotFound {
		t.Fatal("a version the note never had")
	}
	same := e.ok(e.sales, "diff", verb.Args{"path": "general/big", "from": 2, "to": 2}).Render()
	has(t, same, "the text is the same in both versions")
}

func TestUnifiedDiff(t *testing.T) {
	a := strings.Split("a b c d e f g h i j k l", " ")
	b := strings.Split("a b C d e f g h i j k l m", " ")
	got := strings.Join(unified(a, b), "\n")
	want := "@@ -1,6 +1,6 @@\n a\n b\n-c\n+C\n d\n e\n f\n@@ -10,3 +10,4 @@\n j\n k\n l\n+m"
	if got != want {
		t.Fatalf("got\n%s\nwant\n%s", got, want)
	}
	if u := unified(nil, []string{"x"}); strings.Join(u, "|") != "@@ -0,0 +1,1 @@|+x" {
		t.Fatal(u)
	}
}
