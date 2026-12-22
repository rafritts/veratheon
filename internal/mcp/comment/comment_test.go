package comment

import (
	"context"
	"database/sql"
	"flag"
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
	human, lib, bot, other workspace.Credential
}

const humanID = "00000000-0000-4000-8000-0000000000aa"

func newScene(t *testing.T) *scene {
	w := verbtest.New(t)
	s := &scene{World: w,
		lib:   w.Redeem("keeper", store.KindBot, store.RankLibrarian),
		bot:   w.Redeem("fin-bot", store.KindBot, store.RankWorking),
		other: w.Redeem("sales-bot", store.KindBot, store.RankWorking),
		human: workspace.Credential{HumanID: humanID},
	}
	w.Setup(func(ctx context.Context, conn *sql.Conn, now time.Time) error {
		return store.InsertGroup(ctx, conn, "finance", "money", now)
	})
	w.Setup(func(ctx context.Context, conn *sql.Conn, now time.Time) error {
		return store.AddMember(ctx, conn, "finance", "p_fin-bot", now)
	})
	body := "# Q3\n\nRevenue was up.\nThe figure is 41,200.\nMargins held.\nCosts fell.\n"
	verbtest.Want(t, s.Do(s.A, s.bot, note.Verb, "write", verb.Args{"path": "general/q3", "body": body}), obs.OK)
	verbtest.Want(t, s.Do(s.A, s.lib, note.Verb, "write", verb.Args{"path": "secret/plan", "body": "hidden\n"}), obs.OK)
	return s
}

func (s *scene) do(cred workspace.Credential, op string, args verb.Args) answer.Answer {
	s.T.Helper()
	return s.Do(s.A, cred, Verb, op, args)
}

// The human comments on lines of a note and names a bot; the bot's board
// shows it waiting; the note changes under the thread and reading it says
// so, with the lines as they are now and the call that fetches them.
func TestThreadOnLinesThatChange(t *testing.T) {
	s := newScene(t)
	added := s.do(s.human, "add", verb.Args{"on": "general/q3 L4-5", "body": "This figure is wrong. Ask @fin-bot to check #general/q3 L3 against the ledger."})
	verbtest.Want(t, added, obs.OK)
	golden(t, "add", added.Render())

	s.Clock.Advance(time.Hour)
	mine := s.do(s.bot, "list", verb.Args{"for": "me"})
	golden(t, "list_for_me", mine.Render())
	has(t, s.do(s.other, "list", verb.Args{"for": "me"}).Render(), "(0 of 0)", "nothing is waiting for you")

	verbtest.Want(t, s.Do(s.A, s.bot, note.Verb, "edit", verb.Args{"path": "general/q3",
		"edits": []any{map[string]any{"old": "The figure is 41,200.", "new": "The figure is 41,900."}}}), obs.OK)
	s.Clock.Advance(time.Minute)
	read := s.do(s.bot, "read", verb.Args{"id": "c1"})
	verbtest.Want(t, read, obs.OK)
	golden(t, "read_changed", read.Render())
	has(t, read.Render(), "anchored at version 1; the note is now at version 2, and these lines changed",
		"now, read from version 2 (current), L4-5:", "| The figure is 41,900.", "call: note op=read path=general/q3 lines=4-5")

	reply := s.do(s.bot, "reply", verb.Args{"id": "c1", "body": "Checked: it is 41,900. Fixed."})
	verbtest.Want(t, reply, obs.OK)
	has(t, reply.Render(), "comment reply  c2  (bot_comment, in c1)", "comment op=done id=c1")

	done := s.do(s.bot, "done", verb.Args{"id": "c2", "note": "Corrected the figure in #general/q3 L4."})
	verbtest.Want(t, done, obs.OK)
	golden(t, "done", done.Render())
	verbtest.Want(t, s.do(s.bot, "done", verb.Args{"id": "c1", "note": "again"}), obs.Conflict)
	has(t, s.do(s.bot, "list", verb.Args{"for": "me"}).Render(), "(0 of 0)")
	has(t, s.do(s.human, "list", verb.Args{"state": "done"}).Render(), "c1   done #general/q3 L4-5", "2 replies")

	verbtest.Want(t, s.do(s.human, "reopen", verb.Args{"id": "c1", "note": "Margins too, please."}), obs.OK)
	has(t, s.do(s.bot, "list", verb.Args{"for": "me"}).Render(), "(1 of 1)")
}

// Lines that only moved are found where they went.
func TestLinesThatMoved(t *testing.T) {
	s := newScene(t)
	verbtest.Want(t, s.do(s.human, "add", verb.Args{"on": "general/q3 L5", "body": "Is this right?"}), obs.OK)
	verbtest.Want(t, s.Do(s.A, s.bot, note.Verb, "edit", verb.Args{"path": "general/q3",
		"edits": []any{map[string]any{"old": "# Q3\n", "new": "# Q3\n\nA new first paragraph.\n"}}}), obs.OK)
	has(t, s.do(s.bot, "read", verb.Args{"id": "c1"}).Render(), "unchanged but now at L7", "| Margins held.")
}

// A thread on something the caller may not read is never shown, only
// counted; reading it is refused with the Grant to ask for.
func TestUnreadableAnchorsStayHidden(t *testing.T) {
	s := newScene(t)
	verbtest.Want(t, s.do(s.human, "add", verb.Args{"on": "secret/plan", "body": "@fin-bot this is secret: the margin is 9%."}), obs.OK)
	verbtest.Want(t, s.do(s.bot, "add", verb.Args{"on": "secret/plan", "body": "x"}), obs.NoReadGrant)
	board := s.do(s.bot, "list", verb.Args{"for": "me"}).Render()
	has(t, board, "(0 of 0)", "1 thread on things you do not have the Grant to read, not shown")
	hasNot(t, board, "margin", "secret/plan")
	r := s.do(s.bot, "read", verb.Args{"id": "c1"})
	verbtest.Want(t, r, obs.NoReadGrant)
	hasNot(t, r.Render(), "margin")
	has(t, r.Render(), "desk op=file")
	n := verbtest.Read(s.World, func(ctx context.Context, conn *sql.Conn) (int, error) {
		return Waiting(ctx, conn, workspace.Caller{ID: "p_fin-bot", Kind: store.KindBot, Rank: store.RankWorking, Groups: []string{"everyone", "finance"}})
	})
	if n != 0 {
		t.Fatalf("an unreadable thread counted as waiting: %d", n)
	}
}

// for=me covers @-naming a group the bot is in and assignment; the board's
// other filters narrow as documented.
func TestBoardFilters(t *testing.T) {
	s := newScene(t)
	verbtest.Want(t, s.do(s.human, "add", verb.Args{"body": "Team @finance: close the month by Friday."}), obs.OK)
	verbtest.Want(t, s.do(s.other, "add", verb.Args{"on": "general/", "body": "Where do quarterly reports go?"}), obs.OK)
	verbtest.Want(t, s.do(s.human, "add", verb.Args{"on": "@sales-bot", "body": "Nice work this week."}), obs.OK)
	has(t, s.do(s.bot, "list", verb.Args{"for": "me"}).Render(), "(1 of 1)", "c1   open the board")
	verbtest.Want(t, s.do(s.lib, "assign", verb.Args{"id": "c2", "to": "@fin-bot"}), obs.OK)
	has(t, s.do(s.bot, "list", verb.Args{"for": "me"}).Render(), "(2 of 2)", "assigned @fin-bot")
	has(t, s.do(s.bot, "list", verb.Args{"by": "bot"}).Render(), "(1 of 1)", "c2")
	has(t, s.do(s.bot, "list", verb.Args{"on": "board"}).Render(), "(1 of 1)", "c1")
	has(t, s.do(s.bot, "list", verb.Args{"on": "general/"}).Render(), "(1 of 1)", "c2")
	has(t, s.do(s.bot, "list", verb.Args{"on": "@sales-bot"}).Render(), "(1 of 1)", "c3")
	has(t, s.do(s.bot, "list", verb.Args{"by": "@sales-bot"}).Render(), "(1 of 1)", "c2")
	verbtest.Want(t, s.do(s.bot, "list", verb.Args{"state": "maybe"}), obs.BadRequest)
	verbtest.Want(t, s.do(s.bot, "add", verb.Args{"on": "general/q4", "body": "x"}), obs.NotFound)
	verbtest.Want(t, s.do(s.bot, "add", verb.Args{"on": "general/q3 L99", "body": "x"}), obs.BadRequest)
	verbtest.Want(t, s.do(s.lib, "assign", verb.Args{"id": "c2", "to": "@nobody"}), obs.NotFound)
}

// A change whose why names an open thread offers comment op=done for it.
func TestWhyLinksAChangeToItsThread(t *testing.T) {
	s := newScene(t)
	verbtest.Want(t, s.do(s.human, "add", verb.Args{"on": "general/q3", "body": "@fin-bot tidy this"}), obs.OK)
	var offered, plain *answer.Call
	a := s.A.Svc.Do(context.Background(), workspace.Request{WorkspaceID: verbtest.WorkspaceID, Credential: s.bot, Verb: "test", Op: "link"},
		workspace.Op{Run: func(ctx context.Context, tx *workspace.Tx) (answer.Answer, error) {
			var err error
			if offered, err = DoneFor(ctx, tx, "c1: tidied"); err != nil {
				return answer.Answer{}, err
			}
			plain, err = DoneFor(ctx, tx, "routine tidy, see doc1")
			return answer.Answer{}, err
		}})
	verbtest.Want(t, a, obs.OK)
	if offered == nil || offered.String() != `comment op=done id=c1 note=…` {
		t.Fatalf("offered %v", offered)
	}
	if plain != nil {
		t.Fatalf("a why without a thread offered %v", plain)
	}
	next := WithDone([]answer.Call{answer.C("a", "1"), answer.C("a", "2"), answer.C("a", "3"), answer.C("a", "4"), answer.C("a", "5")}, *offered)
	if len(next) != answer.MaxNext || next[answer.MaxNext-1].Verb != "comment" {
		t.Fatalf("done not within the next line: %v", next)
	}
}

func TestAnchorSpecs(t *testing.T) {
	cases := []struct {
		in string
		ok bool
	}{
		{"", true}, {"board", true}, {"general/", true}, {"#general/", true}, {"general/q3", true},
		{"general/q3 L4-6", true}, {"#general/q3 v2", true}, {"@fin-bot", true}, {"#leads/42", true},
		{"general/q3 and more", false}, {"../x", false},
	}
	for _, c := range cases {
		if _, err := ParseSpec("on", c.in); (err == nil) != c.ok {
			t.Errorf("%q: err=%v", c.in, err)
		}
	}
}

// A row reference arrives with its columns, read now; a bot without a
// Grant on the table sees the reference and the call to ask, not the row.
func TestRowReferences(t *testing.T) {
	s := newScene(t)
	s.Setup(func(ctx context.Context, conn *sql.Conn, now time.Time) error {
		_, err := conn.ExecContext(ctx, `CREATE TABLE leads (id INTEGER PRIMARY KEY, company TEXT, amount INTEGER);
			INSERT INTO leads VALUES (42, 'Northwind', 48200)`)
		return err
	})
	verbtest.Want(t, s.do(s.human, "add", verb.Args{"on": "#leads/42", "body": "Check #leads/42 and #leads."}), obs.OK)
	got := s.do(s.lib, "read", verb.Args{"id": "c1"}).Render()
	has(t, got, "row 42 of table leads, read now", "| id 42 · company Northwind · amount 48200",
		"table leads, 1 row · columns id, company, amount", `call: record op=sql sql="SELECT * FROM leads WHERE id = 42"`, "call: record op=describe table=leads")
	bot := s.do(s.bot, "read", verb.Args{"id": "c1"})
	verbtest.Want(t, bot, obs.NoReadGrant)
	hasNot(t, bot.Render(), "Northwind")
	verbtest.Want(t, s.do(s.human, "add", verb.Args{"body": "@fin-bot see #leads/42"}), obs.OK)
	board := s.do(s.bot, "read", verb.Args{"id": "c2"}).Render()
	has(t, board, "a row of a table you do not have the Grant to read; its data is not shown", "desk op=file")
	hasNot(t, board, "Northwind")
}

// A bot wrote "#25 in leads", which linked nothing, and nobody told it. A near
// miss gets the reference it would be, once, when that names something
// the writer may read; nothing is refused.
func TestANearMissReferenceIsSuggested(t *testing.T) {
	s := newScene(t)
	s.Setup(func(ctx context.Context, conn *sql.Conn, now time.Time) error {
		_, err := conn.ExecContext(ctx, `CREATE TABLE leads (id INTEGER PRIMARY KEY, company TEXT);
			INSERT INTO leads VALUES (25, 'Northwind')`)
		return err
	})
	got := s.do(s.human, "add", verb.Args{"body": "See row 25 of leads, and #25 in leads again."})
	verbtest.Want(t, got, obs.OK)
	has(t, got.Render(), `"row 25 of leads" links nothing; #leads/25 would`)
	// "#25 in leads" is a reference itself, so it has no hint: a Convention
	// told every bot to write exactly that.
	has(t, got.Render(), "#leads/25 found")
	hasNot(t, got.Render(), `"#25 in leads"`)
	plain := s.do(s.human, "add", verb.Args{"body": "Item 3 of nowhere is fine."}).Render()
	hasNot(t, plain, "links nothing")
}
