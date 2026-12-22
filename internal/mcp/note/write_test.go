package note

import (
	"strings"
	"testing"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb/verbtest"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

func TestWriteFilesANoteAndReportsTheBlock(t *testing.T) {
	e := newEnv(t)
	e.ok(e.finance, "write", verb.Args{"path": "general/q3-summary", "body": "x"})
	a := e.ok(e.sales, "write", verb.Args{
		"path": "general/plan", "title": "Q3 plan",
		"body":    "# Plan\n\nAsk @finance-bot about #general/q3-summary and #general/q3-sumary.\n",
		"sources": []any{"general/q3-summary", "the October call"},
	})
	text := a.Render()
	golden(t, "write_create", text)
	has(t, text,
		"did:        note write  general/plan  (version 1)",
		"where:      area general · custodian the human (there is no librarian or Chief of Staff)",
		"changed:    new note · 3 lines", `75 B · title "Q3 plan"`,
		"Rules: none apply here",
		"references: #general/q3-summary, @finance-bot found, 1 not found (#general/q3-sumary; nearest: #general/q3-summary)",
		"sources: 2 declared",
		"undo:       note op=undo path=general/plan",
		"note op=status path=general/plan since=1",
	)
	hasNot(t, text, "note op=read path=general/plan")
	if n := e.note("general/plan"); n.Title != "Q3 plan" || n.Version != 1 {
		t.Fatalf("%+v", n)
	}
	plain := e.ok(e.sales, "write", verb.Args{"path": "general/bare", "body": "no refs"}).Render()
	has(t, plain, "sources: none declared")
	hasNot(t, plain, "references:")
	// A bot that sent title= spent a second call checking it was set, as
	// the receipt did not say; it says so, and says a changed title as a
	// change.
	retitled := e.ok(e.sales, "write", verb.Args{"path": "general/plan", "mode": "append", "title": "Q4 plan", "body": "More."}).Render()
	has(t, retitled, `title "Q3 plan" → "Q4 plan"`)
}

// A bot sent sources=[#general/q3-summary,the October call] as text, not
// JSON, and was told "1 declared". The door reads it as the list it meant.
func TestWriteReadsABracketedSourcesTextAsAList(t *testing.T) {
	e := newEnv(t)
	e.ok(e.finance, "write", verb.Args{"path": "general/q3-summary", "body": "x"})
	text := e.ok(e.sales, "write", verb.Args{"path": "general/plan", "body": "y",
		"sources": "[#general/q3-summary, the October call]"}).Render()
	has(t, text, "sources: 2 declared", `"the October call" → kept as text`)
}

func TestWriteWithoutAPathLandsInTheHomeFolder(t *testing.T) {
	e := newEnv(t)
	a := e.ok(e.sales, "write", verb.Args{"title": "Weekly Numbers!", "body": "x"})
	has(t, a.Render(), "filed in your home folder as home/sales-bot/weekly-numbers.", "area home · custodian you")
	e.ok(e.sales, "write", verb.Args{"title": "Weekly numbers", "body": "y"})
	if n := e.note("home/sales-bot/weekly-numbers-2"); n.Body != "y" {
		t.Fatalf("a second note of the same title is filed beside the first: %+v", n)
	}
	e.ok(e.sales, "write", verb.Args{"body": "# From The Heading\ntext"})
	if n := e.note("home/sales-bot/from-the-heading"); n.Title != "From The Heading" {
		t.Fatalf("the title comes from the first heading: %+v", n)
	}
	e.ok(e.guest, "write", verb.Args{"body": "nothing to name it by"})
	if !e.exists("guests/coder/note-2026-11-26") {
		t.Fatal("a guest's note with nothing to name it by is filed in its home folder by date")
	}
}

func TestCreatingAPathSomeoneFiledFirstIsRefused(t *testing.T) {
	e := newEnv(t)
	e.ok(e.finance, "write", verb.Args{"path": "general/a", "body": "first"})
	e.Clock.Advance(3 * time.Minute)
	a := e.do(e.sales, "write", verb.Args{"path": "general/a", "body": "second"})
	verbtest.Want(t, a, obs.Conflict)
	has(t, a.Render(), "A note already exists at general/a: finance-bot created it 3 minutes ago.", "fix:     note op=read path=general/a")
	if e.note("general/a").Body != "first" {
		t.Fatal("the first note stands")
	}
}

func TestAStaleReplaceIsCarriedAcrossOrRefused(t *testing.T) {
	e := newEnv(t)
	base := "# Plan\nline one\nline two\nline three\nline four\nline five\n"
	e.ok(e.sales, "write", verb.Args{"path": "general/plan", "body": base})
	e.Clock.Advance(time.Minute)
	e.ok(e.finance, "write", verb.Args{"path": "general/plan", "based_on": 1,
		"body": strings.Replace(base, "line one", "line one, by finance", 1)})
	e.Clock.Advance(time.Minute)

	merged := e.ok(e.sales, "write", verb.Args{"path": "general/plan", "based_on": 1,
		"body": strings.Replace(base, "line five", "line five, by sales", 1)})
	golden(t, "replace_merged", merged.Render())
	has(t, merged.Render(),
		"carried across: your change was based on version 1; version 2 by finance-bot, 1 minute ago, changed other lines, so both are kept",
		"recent:     finance-bot changed this note 1 minute ago (version 2)",
		"undo:       note op=undo path=general/plan")
	n := e.note("general/plan")
	if n.Version != 3 || !strings.Contains(n.Body, "line one, by finance") || !strings.Contains(n.Body, "line five, by sales") {
		t.Fatalf("both changes are kept: %+v", n)
	}

	e.Clock.Advance(time.Minute)
	e.ok(e.sales, "write", verb.Args{"path": "general/plan", "based_on": 3,
		"body": strings.Replace(n.Body, "line one, by finance", "line one, by sales", 1)})
	e.Clock.Advance(time.Minute)
	stale := e.do(e.finance, "write", verb.Args{"path": "general/plan", "based_on": 3,
		"body": strings.Replace(n.Body, "line one, by finance", "line one, rewritten by finance", 1)})
	verbtest.Want(t, stale, obs.Conflict)
	golden(t, "replace_refused", stale.Render())
	has(t, stale.Render(),
		"based on version 3, but the note is now at version 4: version 4 by sales-bot, 1 minute ago, changed the same lines you did. Nothing was changed.",
		"version 4 has:", "| line one, by sales", "yours has:", "| line one, rewritten by finance",
		"fix:     note op=read path=general/plan")
	if e.note("general/plan").Version != 4 {
		t.Fatal("a refused replace changes nothing")
	}
}

func TestReplaceAndAppendNeedTheRightArguments(t *testing.T) {
	e := newEnv(t)
	e.ok(e.sales, "write", verb.Args{"path": "general/a", "body": "x"})
	e.ok(e.finance, "write", verb.Args{"path": "general/f", "body": "x"})
	cases := []struct {
		name string
		args verb.Args
		code obs.Code
		want string
	}{
		{"replace without based_on", verb.Args{"path": "general/f", "mode": "replace", "body": "y"}, obs.BadRequest, "based_on is required"},
		{"based_on with append", verb.Args{"path": "general/a", "mode": "append", "based_on": 1, "body": "y"}, obs.BadRequest, "only for mode=replace"},
		{"unknown mode", verb.Args{"path": "general/a", "mode": "overwrite", "body": "y"}, obs.BadRequest, "create, replace or append"},
		{"no body", verb.Args{"path": "general/a"}, obs.BadRequest, "body is required"},
		{"a future version", verb.Args{"path": "general/a", "based_on": 9, "body": "y"}, obs.NotFound, "has no version 9; it is at version 1"},
		{"replace a note that is not there", verb.Args{"path": "general/b", "based_on": 1, "body": "y"}, obs.NotFound, "closest: general/a"},
		{"path ending in a slash", verb.Args{"path": "general/", "body": "y"}, obs.BadRequest, "names a folder"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			a := e.do(e.sales, "write", c.args)
			verbtest.Want(t, a, c.code)
			has(t, a.Render(), c.want)
		})
	}
}

func TestAppendsFromTwoBotsBothLand(t *testing.T) {
	e := newEnv(t)
	e.ok(e.sales, "write", verb.Args{"path": "general/log", "body": "start"})
	e.ok(e.sales, "write", verb.Args{"path": "general/log", "mode": "append", "body": "from sales\n"})
	a := e.on(e.B, e.finance, "write", verb.Args{"path": "general/log", "mode": "append", "body": "from finance\n"})
	verbtest.Want(t, a, obs.OK)
	has(t, a.Render(), "appended at the end · 1 line added, 0 removed", "recent:     sales-bot changed this note just now (version 2)")
	if got := e.note("general/log").Body; got != "start\nfrom sales\nfrom finance\n" {
		t.Fatalf("%q", got)
	}
	created := e.ok(e.sales, "write", verb.Args{"path": "general/new-log", "mode": "append", "body": "first"})
	has(t, created.Render(), "new note")
}

// A body is stored exactly as sent; when it begins or ends with blank
// lines the receipt says they were kept, as a bot could not tell whether
// its leading blank lines had been stripped.
func TestWriteSaysBlankEdgesWereKept(t *testing.T) {
	e := newEnv(t)
	a := e.ok(e.sales, "write", verb.Args{"path": "general/edges", "body": "\n\n# Plan\nShip.\n\n\n"}).Render()
	has(t, a, "text: stored exactly as sent, with its 2 leading blank lines and 2 trailing blank lines")
	if n := e.note("general/edges"); n.Body != "\n\n# Plan\nShip.\n\n\n" {
		t.Fatalf("body not kept as sent: %q", n.Body)
	}
	plain := e.ok(e.sales, "write", verb.Args{"path": "general/plain", "body": "# Plan\nShip.\n"}).Render()
	hasNot(t, plain, "text: stored")
	app := e.ok(e.sales, "write", verb.Args{"path": "general/plain", "mode": "append", "body": "\nMore."}).Render()
	has(t, app, "text: stored exactly as sent, with its 1 leading blank line")
}

// note op=help says what \n in body= does: a closer could not tell and
// sent real newlines to be safe. The help and the store agree.
func TestBodyNewlinesAreAsHelpSays(t *testing.T) {
	e := newEnv(t)
	e.ok(e.sales, "write", verb.Args{"path": "general/lines", "body": "one\ntwo\\nthree"})
	if n := e.note("general/lines"); n.Body != "one\ntwo\\nthree" {
		t.Fatalf("body stored as %q", n.Body)
	}
	o, _ := New(nil).Find("write")
	for _, a := range o.Args {
		if a.Name == "body" && !strings.Contains(a.Summary, "a backslash and n that arrive as two characters are kept as written") {
			t.Errorf("help on body= does not say what \\n does: %s", a.Summary)
		}
	}
}
