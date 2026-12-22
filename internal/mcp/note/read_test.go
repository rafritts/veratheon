package note

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb/verbtest"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

// longNote is 331 lines in three sections.
func longNote() string {
	var b strings.Builder
	b.WriteString("# Handbook\n")
	for _, name := range []string{"Returns", "Refunds", "Escalation"} {
		fmt.Fprintf(&b, "## %s\n", name)
		for i := 1; i <= 109; i++ {
			fmt.Fprintf(&b, "%s rule %d: answer within one day.\n", name, i)
		}
	}
	return b.String()
}

func TestReadingAShortNoteGivesItWhole(t *testing.T) {
	e := newEnv(t)
	e.ok(e.sales, "write", verb.Args{"path": "general/memo", "title": "Memo", "body": memo + "See @finance-bot.\n"})
	e.Clock.Advance(2 * time.Minute)
	a := e.ok(e.finance, "read", verb.Args{"path": "general/memo"})
	text := a.Render()
	has(t, text,
		"note general/memo · version 1 · 7 lines, 81 B · changed by sales-bot 2 minutes ago",
		"title: Memo",
		"references: @finance-bot (working bot)",
		"\n\n═══ note text, as stored (the ═══ lines are not part of it) ═══\n# Memo\nThe price is 40.",
		"See @finance-bot.\n═══ end of note text ═══",
		"where:  area general · custodian the human (there is no librarian or Chief of Staff)",
		"recent: sales-bot changed this note 2 minutes ago (version 1)",
		`note op=write path=general/memo mode=replace based_on=1 body=…`,
		"note op=status path=general/memo since=1")
	hasNot(t, text, "outline:", "showing lines")
	// The author's own change is not "recent" news to it.
	hasNot(t, e.ok(e.sales, "read", verb.Args{"path": "general/memo"}).Render(), "recent:")
	e.Clock.Advance(10 * time.Minute)
	hasNot(t, e.ok(e.finance, "read", verb.Args{"path": "general/memo"}).Render(), "recent:")
}

func TestALongNoteIsNotDumped(t *testing.T) {
	e := newEnv(t)
	e.ok(e.sales, "write", verb.Args{"path": "general/handbook", "body": longNote()})
	a := e.ok(e.finance, "read", verb.Args{"path": "general/handbook"})
	text := a.Render()
	golden(t, "read_long", text)
	has(t, text,
		"331 lines",
		"outline:\n  L1-331     # Handbook\n  L2-111       ## Returns\n  L112-221     ## Refunds",
		"showing lines 1–200 of 331",
		"Refunds rule 88: answer within one day.",
		"note op=read path=general/handbook lines=201-331")
	hasNot(t, text, "Refunds rule 89:")

	rest := e.ok(e.finance, "read", verb.Args{"path": "general/handbook", "lines": "201-331"}).Render()
	has(t, rest, "showing lines 201–331 of 331", "Escalation rule 109:")
	hasNot(t, rest, "Refunds rule 88: answer", "note op=read path=general/handbook lines=")

	section := e.ok(e.finance, "read", verb.Args{"path": "general/handbook", "lines": "112-115"}).Render()
	has(t, section, "showing lines 112–115 of 331", "## Refunds\nRefunds rule 1: answer within one day.\nRefunds rule 2")

	past := e.do(e.finance, "read", verb.Args{"path": "general/handbook", "lines": "400-410"})
	verbtest.Want(t, past, obs.BadRequest)
	has(t, past.Render(), "has 331 lines, so lines 400-410 do not exist")
}

func TestOneHugeLineIsCutAndSaysSo(t *testing.T) {
	e := newEnv(t)
	e.ok(e.sales, "write", verb.Args{"path": "general/blob", "body": strings.Repeat("é", 10000)})
	text := e.ok(e.sales, "read", verb.Args{"path": "general/blob"}).Render()
	has(t, text, "showing lines 1–1 of 1 (line 1 is longer than one read carries; its first 8.0 KB are shown)")
}

func TestReadingAPastVersion(t *testing.T) {
	e := newEnv(t)
	e.ok(e.sales, "write", verb.Args{"path": "general/memo", "body": "one"})
	e.ok(e.sales, "write", verb.Args{"path": "general/memo", "based_on": 1, "body": "two"})
	a := e.ok(e.finance, "read", verb.Args{"path": "general/memo", "version": 1})
	has(t, a.Render(), "version 1, not current (current is 2)", "═══\none\n═══ end of note text ═══", "note op=restore path=general/memo version=1")
	verbtest.Want(t, e.do(e.finance, "read", verb.Args{"path": "general/memo", "version": 3}), obs.NotFound)
	nf := e.do(e.finance, "read", verb.Args{"path": "general/mem0"})
	verbtest.Want(t, nf, obs.NotFound)
	has(t, nf.Render(), "There is no note at general/mem0.", "closest: general/memo", "fix:     note op=read path=general/memo")
}

func TestStatusAnswersWhetherItChanged(t *testing.T) {
	e := newEnv(t)
	e.ok(e.sales, "write", verb.Args{"path": "general/memo", "body": memo})
	e.Clock.Advance(time.Hour)
	e.ok(e.finance, "edit", verb.Args{"path": "general/memo", "edits": edits("40", "45\nplus tax")})
	e.Clock.Advance(4 * time.Minute)

	a := e.ok(e.sales, "status", verb.Args{"path": "general/memo", "since": 1})
	golden(t, "status_since", a.Render())
	has(t, a.Render(),
		"note general/memo · version 2 · 7 lines, 72 B · changed by finance-bot 4 minutes ago: 2 lines added, 1 removed",
		"changed since version 1: yes, version 2 by finance-bot, 4 minutes ago",
		"recent: finance-bot changed this note 4 minutes ago (version 2)")
	hasNot(t, a.Render(), "price is")
	same := e.ok(e.sales, "status", verb.Args{"path": "general/memo", "since": 2}).Render()
	has(t, same, "unchanged since version 2", "based_on=2")
	plain := e.ok(e.sales, "status", verb.Args{"path": "general/memo"}).Render()
	hasNot(t, plain, "since version")
}

func TestListIsCappedAndHonest(t *testing.T) {
	e := newEnv(t)
	for i := range 23 {
		e.ok(e.sales, "write", verb.Args{"path": fmt.Sprintf("general/n%02d", i), "title": fmt.Sprintf("Note %d", i), "body": "x"})
	}
	e.ok(e.sales, "write", verb.Args{"path": "home/sales-bot/private", "body": "x"})
	a := e.ok(e.finance, "list", verb.Args{"folder": "general"})
	has(t, a.Render(), "notes under general/: showing 1–20 of 23", `general/n00  "Note 0" · v1 · 1 line · changed by sales-bot just now`,
		"note op=list folder=general/ from=20")
	hasNot(t, a.Render(), "general/n20")
	more := e.ok(e.finance, "list", verb.Args{"folder": "general/", "from": 20}).Render()
	has(t, more, "showing 21–23 of 23", "general/n22")

	all := e.ok(e.finance, "list", verb.Args{"folder": "/"}).Render()
	has(t, all, "notes under the whole workspace: showing 1–20 of 23", "1 more you hold no Grant to read")
	hasNot(t, all, "private")
	home := e.ok(e.sales, "list", verb.Args{}).Render()
	has(t, home, "notes under home/sales-bot/: showing 1–1 of 1")
}

func TestRestoreBringsBackAPastVersion(t *testing.T) {
	e := newEnv(t)
	e.ok(e.sales, "write", verb.Args{"path": "general/memo", "body": memo})
	edit := e.ok(e.finance, "edit", verb.Args{"path": "general/memo", "edits": edits("40", "45")})
	has(t, edit.Render(), "undo:       note op=undo path=general/memo")
	a := e.ok(e.finance, "restore", verb.Args{"path": "general/memo", "version": 1})
	has(t, a.Render(), "did:        note restore  general/memo  (version 3)", "brought back version 1 (made by sales-bot just now)",
		"undo:       note op=undo path=general/memo")
	if n := e.note("general/memo"); n.Body != memo || n.Version != 3 {
		t.Fatalf("%+v", n)
	}
	same := e.ok(e.finance, "restore", verb.Args{"path": "general/memo", "version": 1})
	if same.Status != nil || !strings.Contains(same.Body, "Nothing was changed") {
		t.Fatalf("%s", same.Render())
	}
}

// A read says how many other notes refer to the note, and where to see them.
func TestReadSaysWhatRefersToIt(t *testing.T) {
	e := newEnv(t)
	e.ok(e.sales, "write", verb.Args{"path": "general/a", "body": "alpha\n"})
	if strings.Contains(e.ok(e.sales, "read", verb.Args{"path": "general/a"}).Render(), "referred to by") {
		t.Fatal("nothing refers to it yet")
	}
	e.ok(e.sales, "write", verb.Args{"path": "general/b", "body": "see #general/a\n"})
	e.ok(e.sales, "write", verb.Args{"path": "general/c", "body": "and #general/a L1\n"})
	got := e.ok(e.sales, "read", verb.Args{"path": "general/a"}).Render()
	if !strings.Contains(got, "referred to by: 2 other notes · look at=general/a shows which") {
		t.Fatalf("read:\n%s", got)
	}
}

// A read's wrapper pasted back into a write is refused, in every op that
// writes a note's text, and nothing is changed: a bot doing a replace could
// paste a read's header and footer back as if they were the note.
func TestAReadsWrapperIsNeverWritten(t *testing.T) {
	e := newEnv(t)
	e.ok(e.sales, "write", verb.Args{"path": "general/memo", "body": "one\ntwo"})
	read := e.ok(e.sales, "read", verb.Args{"path": "general/memo"}).Render()
	inner := read[strings.Index(read, "═══ note text") : strings.Index(read, "═══ end of note text ═══")+len("═══ end of note text ═══")]
	header := strings.SplitN(read, "\n", 2)[0]
	for name, args := range map[string]verb.Args{
		"replace with the frame":   {"path": "general/memo", "based_on": 1, "body": inner},
		"replace with the header":  {"path": "general/memo", "based_on": 1, "body": header + "\n\none\nthree"},
		"append with the end line": {"path": "general/memo", "mode": "append", "body": "three\n═══ end of note text ═══"},
		"create with the frame":    {"path": "general/copy", "body": inner},
	} {
		a := e.do(e.sales, "write", verb.Args(args))
		verbtest.Want(t, a, obs.BadRequest)
		has(t, a.Render(), "holds a line of a read's wrapper")
		_ = name
	}
	a := e.do(e.sales, "edit", verb.Args{"path": "general/memo", "edits": []any{map[string]any{"old": "two", "new": "═══ end of note text ═══"}}})
	verbtest.Want(t, a, obs.BadRequest)
	if n := e.note("general/memo"); n.Version != 1 || n.Body != "one\ntwo" {
		t.Fatalf("a refused write changed the note: %+v", n)
	}
	// What is between the frame goes back unchanged.
	body := strings.TrimSuffix(strings.SplitN(inner, "\n", 2)[1], "\n═══ end of note text ═══")
	e.ok(e.sales, "write", verb.Args{"path": "general/memo", "based_on": 1, "body": body + "\nthree"})
	if n := e.note("general/memo"); n.Body != "one\ntwo\nthree" {
		t.Fatalf("body: %q", n.Body)
	}
}
