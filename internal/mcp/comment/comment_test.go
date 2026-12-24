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

	"github.com/rafritts/veratheon/internal/mcp/answer"
	"github.com/rafritts/veratheon/internal/mcp/verb"
	"github.com/rafritts/veratheon/internal/mcp/verb/verbtest"
	"github.com/rafritts/veratheon/internal/obs"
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
	body := "# Q3\n\nRevenue was up.\nThe figure is 41,200.\nMargins held.\nCosts fell.\n"
	w.Setup(func(ctx context.Context, conn *sql.Conn, now time.Time) error {
		_, err := store.InsertNote(ctx, conn, "general/q3", "Q3", body, store.TyrantID, now)
		return err
	})
	return s
}

func (s *scene) editNote(path, old, repl string) {
	s.T.Helper()
	s.Setup(func(ctx context.Context, conn *sql.Conn, now time.Time) error {
		n, err := store.NoteByPath(ctx, conn, path)
		if err != nil {
			return err
		}
		n.Body = strings.Replace(n.Body, old, repl, 1)
		n.Author = store.TyrantID
		n.Event = store.EventEdit
		_, err = store.UpdateNote(ctx, conn, n, n.Version, now)
		return err
	})
}

func (s *scene) do(cred workspace.Credential, op string, args verb.Args) answer.Answer {
	s.T.Helper()
	return s.Do(s.A, cred, Verb, op, args)
}

// The human comments on lines of a note and names @tyrant; Tyrant's board
// shows it waiting; the note changes under the thread and reading it says
// so, with the lines as they are now and the call that fetches them.
func TestThreadOnLinesThatChange(t *testing.T) {
	s := newScene(t)
	added := s.do(s.human, "add", verb.Args{"on": "general/q3 L4-5", "body": "This figure is wrong. Ask @tyrant to check #general/q3 L3 against the ledger."})
	verbtest.Want(t, added, obs.OK)
	golden(t, "add", added.Render())

	s.Clock.Advance(time.Hour)
	mine := s.do(s.tyrant, "list", verb.Args{"for": "me"})
	golden(t, "list_for_me", mine.Render())
	has(t, s.do(s.human, "list", verb.Args{"for": "me"}).Render(), "(0 of 0)", "nothing is waiting for you")

	s.editNote("general/q3", "The figure is 41,200.", "The figure is 41,900.")
	s.Clock.Advance(time.Minute)
	read := s.do(s.tyrant, "read", verb.Args{"id": "c1"})
	verbtest.Want(t, read, obs.OK)
	golden(t, "read_changed", read.Render())
	has(t, read.Render(), "anchored at version 1; the note is now at version 2, and these lines changed",
		"now, read from version 2 (current), L4-5:", "| The figure is 41,900.", "call: note op=read path=general/q3 lines=4-5")

	reply := s.do(s.tyrant, "reply", verb.Args{"id": "c1", "body": "Checked: it is 41,900. Fixed."})
	verbtest.Want(t, reply, obs.OK)
	has(t, reply.Render(), "comment reply  c2  (agent_comment, in c1)", "comment op=done id=c1")

	done := s.do(s.tyrant, "done", verb.Args{"id": "c2", "note": "Corrected the figure in #general/q3 L4."})
	verbtest.Want(t, done, obs.OK)
	golden(t, "done", done.Render())
	verbtest.Want(t, s.do(s.tyrant, "done", verb.Args{"id": "c1", "note": "again"}), obs.Conflict)
	has(t, s.do(s.tyrant, "list", verb.Args{"for": "me"}).Render(), "(0 of 0)")
	has(t, s.do(s.human, "list", verb.Args{"state": "done"}).Render(), "c1   done #general/q3 L4-5", "2 replies")

	verbtest.Want(t, s.do(s.human, "reopen", verb.Args{"id": "c1", "note": "Margins too, please."}), obs.OK)
	has(t, s.do(s.tyrant, "list", verb.Args{"for": "me"}).Render(), "(1 of 1)")
}

// Lines that only moved are found where they went.
func TestLinesThatMoved(t *testing.T) {
	s := newScene(t)
	verbtest.Want(t, s.do(s.human, "add", verb.Args{"on": "general/q3 L5", "body": "Is this right?"}), obs.OK)
	s.editNote("general/q3", "# Q3\n", "# Q3\n\nA new first paragraph.\n")
	has(t, s.do(s.tyrant, "read", verb.Args{"id": "c1"}).Render(), "unchanged but now at L7", "| Margins held.")
}

// Waiting counts open threads assigned to or mentioning the caller.
func TestWaitingCountsOpenThreads(t *testing.T) {
	s := newScene(t)
	tyrantCaller := workspace.Caller{ID: store.TyrantID, Name: store.TyrantName, Kind: store.KindAgent}
	humanCaller := workspace.Caller{ID: store.HumanID, Name: store.HumanName, Kind: store.KindHuman}
	count := func(who workspace.Caller) int {
		return verbtest.Read(s.World, func(ctx context.Context, conn *sql.Conn) (int, error) {
			return Waiting(ctx, conn, who)
		})
	}

	verbtest.Want(t, s.do(s.human, "add", verb.Args{"on": "general/q3", "body": "@tyrant please check this."}), obs.OK)
	verbtest.Want(t, s.do(s.tyrant, "add", verb.Args{"body": "@human ready for review."}), obs.OK)
	verbtest.Want(t, s.do(s.human, "add", verb.Args{"body": "General note without mention."}), obs.OK)
	if got := count(tyrantCaller); got != 1 {
		t.Fatalf("tyrant waiting = %d, want 1", got)
	}
	if got := count(humanCaller); got != 1 {
		t.Fatalf("human waiting = %d, want 1", got)
	}

	// Assigning the unmentioned thread to @tyrant makes it wait for Tyrant.
	verbtest.Want(t, s.do(s.human, "assign", verb.Args{"id": "c3", "to": "@tyrant"}), obs.OK)
	if got := count(tyrantCaller); got != 2 {
		t.Fatalf("tyrant waiting after assign = %d, want 2", got)
	}
	verbtest.Want(t, s.do(s.tyrant, "assign", verb.Args{"id": "c3", "to": "none"}), obs.OK)
	if got := count(tyrantCaller); got != 1 {
		t.Fatalf("tyrant waiting after unassign = %d, want 1", got)
	}

	// Closing a thread removes it from Waiting.
	verbtest.Want(t, s.do(s.tyrant, "done", verb.Args{"id": "c1", "note": "Checked."}), obs.OK)
	if got := count(tyrantCaller); got != 0 {
		t.Fatalf("tyrant waiting after done = %d, want 0", got)
	}
}

// for=me covers @-mentions and assignment; the board's other filters narrow
// as documented.
func TestBoardFilters(t *testing.T) {
	s := newScene(t)
	verbtest.Want(t, s.do(s.human, "add", verb.Args{"body": "@tyrant close the month by Friday."}), obs.OK)
	verbtest.Want(t, s.do(s.tyrant, "add", verb.Args{"on": "general/", "body": "Where do quarterly reports go?"}), obs.OK)
	verbtest.Want(t, s.do(s.human, "add", verb.Args{"on": "@tyrant", "body": "Nice work this week."}), obs.OK)
	has(t, s.do(s.tyrant, "list", verb.Args{"for": "me"}).Render(), "(1 of 1)", "c1   open the board")
	verbtest.Want(t, s.do(s.human, "assign", verb.Args{"id": "c2", "to": "@tyrant"}), obs.OK)
	has(t, s.do(s.tyrant, "list", verb.Args{"for": "me"}).Render(), "(2 of 2)", "assigned @tyrant")
	verbtest.Want(t, s.do(s.tyrant, "assign", verb.Args{"id": "c2", "to": "@human"}), obs.OK)
	has(t, s.do(s.human, "list", verb.Args{"for": "me"}).Render(), "(1 of 1)", "assigned @human")
	has(t, s.do(s.tyrant, "list", verb.Args{"by": "agent"}).Render(), "(1 of 1)", "c2")
	has(t, s.do(s.tyrant, "list", verb.Args{"by": "human"}).Render(), "(2 of 2)")
	has(t, s.do(s.tyrant, "list", verb.Args{"on": "board"}).Render(), "(1 of 1)", "c1")
	has(t, s.do(s.tyrant, "list", verb.Args{"on": "general/"}).Render(), "(1 of 1)", "c2")
	has(t, s.do(s.tyrant, "list", verb.Args{"on": "@tyrant"}).Render(), "(1 of 1)", "c3")
	has(t, s.do(s.tyrant, "list", verb.Args{"by": "@tyrant"}).Render(), "(1 of 1)", "c2")
	verbtest.Want(t, s.do(s.tyrant, "list", verb.Args{"state": "maybe"}), obs.BadRequest)
	verbtest.Want(t, s.do(s.tyrant, "add", verb.Args{"on": "general/q4", "body": "x"}), obs.NotFound)
	verbtest.Want(t, s.do(s.tyrant, "add", verb.Args{"on": "general/q3 L99", "body": "x"}), obs.BadRequest)
	verbtest.Want(t, s.do(s.human, "assign", verb.Args{"id": "c2", "to": "@nobody"}), obs.NotFound)
}

// A change whose why names an open thread offers comment op=done for it.
func TestWhyLinksAChangeToItsThread(t *testing.T) {
	s := newScene(t)
	verbtest.Want(t, s.do(s.human, "add", verb.Args{"on": "general/q3", "body": "@tyrant tidy this"}), obs.OK)
	var offered, plain *answer.Call
	a := s.A.Svc.Do(context.Background(), workspace.Request{WorkspaceID: verbtest.WorkspaceID, Credential: s.tyrant, Verb: "test", Op: "link"},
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
		{"general/q3 L4-6", true}, {"#general/q3 v2", true}, {"@tyrant", true}, {"#leads/42", true},
		{"general/q3 and more", false}, {"../x", false},
	}
	for _, c := range cases {
		if _, err := ParseSpec("on", c.in); (err == nil) != c.ok {
			t.Errorf("%q: err=%v", c.in, err)
		}
	}
}

// A row reference arrives with its columns, read now; an absent row is noted.
func TestRowReferences(t *testing.T) {
	s := newScene(t)
	s.Setup(func(ctx context.Context, conn *sql.Conn, now time.Time) error {
		_, err := conn.ExecContext(ctx, `CREATE TABLE leads (id INTEGER PRIMARY KEY, company TEXT, amount INTEGER);
			INSERT INTO leads VALUES (42, 'Northwind', 48200)`)
		return err
	})
	verbtest.Want(t, s.do(s.human, "add", verb.Args{"on": "#leads/42", "body": "Check #leads/42 and #leads."}), obs.OK)
	got := s.do(s.tyrant, "read", verb.Args{"id": "c1"}).Render()
	has(t, got, "row 42 of table leads, read now", "| id 42 · company Northwind · amount 48200",
		"table leads, 1 row · columns id, company, amount", `call: record op=sql sql="SELECT * FROM leads WHERE id = 42"`, "call: record op=describe table=leads")

	missing := s.do(s.tyrant, "add", verb.Args{"body": "Check #leads/999."})
	verbtest.Want(t, missing, obs.OK)
	has(t, missing.Render(), "1 row not there now (#leads/999; kept as written, and checked again when read)")
}

// A near miss gets the reference it would be, once, when that names
// something in the workspace; nothing is refused.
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
	// "#25 in leads" is a reference itself, so it has no hint.
	has(t, got.Render(), "#leads/25 found")
	hasNot(t, got.Render(), `"#25 in leads"`)
	plain := s.do(s.human, "add", verb.Args{"body": "Item 3 of nowhere is fine."}).Render()
	hasNot(t, plain, "links nothing")
}
