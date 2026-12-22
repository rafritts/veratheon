package note

import (
	"fmt"
	"testing"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb/verbtest"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
)

// A bot that fixed a link in the Convention it had filed a minute before
// was refused for want of based_on, though it wrote the only version there
// was.
func TestTheAuthorRewritesItsOwnNoteWithoutBasedOn(t *testing.T) {
	e := newEnv(t)
	e.ok(e.sales, "write", verb.Args{"path": "general/plan", "body": "see #general/q3"})
	a := e.ok(e.sales, "write", verb.Args{"path": "general/plan", "body": "see #general/q4"})
	has(t, a.Render(), "replaced version 1, which you wrote, so no based_on was needed", "(version 2)")
	if n := e.note("general/plan"); n.Body != "see #general/q4" || n.Version != 2 {
		t.Fatalf("%+v", n)
	}
	// After its own edit, and with mode=replace sent bare, it is the same.
	e.ok(e.sales, "edit", verb.Args{"path": "general/plan", "edits": []any{map[string]any{"old": "q4", "new": "q5"}}})
	e.ok(e.sales, "write", verb.Args{"path": "general/plan", "mode": "replace", "body": "third"})
	if n := e.note("general/plan"); n.Body != "third" || n.Version != 4 {
		t.Fatalf("%+v", n)
	}
}

func TestARewriteWithoutBasedOnIsRefusedUnlessTheCallerWroteWhatIsThere(t *testing.T) {
	// base is the based_on the refusal names: the version the caller last
	// wrote whole, when it did. Without one the fix is a read.
	cases := []struct {
		name    string
		byOther bool // finance-bot filed the note, not sales-bot
		base    string
		after   func(e *env)
	}{
		{"another bot wrote it", true, "", func(e *env) {}},
		{"another bot changed it since", false, "1", func(e *env) {
			e.ok(e.finance, "write", verb.Args{"path": "general/a", "mode": "append", "body": "more"})
		}},
		{"the human changed it since", false, "1", func(e *env) {
			human := e.Redeem("owner", store.KindHuman, store.RankHuman)
			e.ok(human, "write", verb.Args{"path": "general/a", "mode": "append", "body": "more"})
		}},
		{"the caller undid its own change", false, "1", func(e *env) {
			e.ok(e.sales, "write", verb.Args{"path": "general/a", "mode": "append", "body": "mine"})
			e.ok(e.sales, "undo", verb.Args{"path": "general/a"})
		}},
		{"the caller only edited a passage", true, "", func(e *env) {
			e.ok(e.sales, "edit", verb.Args{"path": "general/a", "edits": []any{map[string]any{"old": "first", "new": "1st"}}})
		}},
		{"the caller only appended to it", true, "", func(e *env) {
			e.ok(e.sales, "write", verb.Args{"path": "general/a", "mode": "append", "body": "tail"})
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := newEnv(t)
			author := e.sales
			if c.byOther {
				author = e.finance
			}
			e.ok(author, "write", verb.Args{"path": "general/a", "body": "first"})
			c.after(e)
			before := e.note("general/a")
			a := e.do(e.sales, "write", verb.Args{"path": "general/a", "body": "second"})
			verbtest.Want(t, a, obs.Conflict)
			has(t, a.Render(), "A note already exists at general/a")
			bare := e.do(e.sales, "write", verb.Args{"path": "general/a", "mode": "replace", "body": "second"})
			verbtest.Want(t, bare, obs.BadRequest)
			has(t, bare.Render(), "based_on is required")
			for _, r := range []string{a.Render(), bare.Render()} {
				if c.base != "" {
					has(t, r, "Send based_on="+c.base+", the version you wrote", "fix:", "note op=write path=general/a mode=replace based_on="+c.base+" body=…")
				} else {
					hasNot(t, r, "based_on="+c.base+" body")
				}
			}
			if c.base == "" {
				// Refused with no version to send, a bot spent a call
				// finding it: the fix names the note's.
				v := fmt.Sprint(before.Version)
				has(t, bare.Render(), "general/a is at version "+v+", last changed by ", "if that is the version you read, send based_on="+v+". Nothing was written.",
					"note op=write path=general/a mode=replace based_on="+v+" body=…")
			}
			if n := e.note("general/a"); n.Version != before.Version || n.Body != before.Body {
				t.Fatalf("the note was changed: %+v", n)
			}
		})
	}
}

func TestBasedOnIsCheckedEvenForTheAuthor(t *testing.T) {
	e := newEnv(t)
	e.ok(e.sales, "write", verb.Args{"path": "general/a", "body": "first"})
	e.ok(e.sales, "write", verb.Args{"path": "general/a", "body": "second"})
	a := e.do(e.sales, "write", verb.Args{"path": "general/a", "based_on": 7, "body": "third"})
	if !a.Refused() {
		t.Fatalf("a based_on past the current version is refused, author or not: %s", a.Render())
	}
	zero := e.do(e.sales, "write", verb.Args{"path": "general/a", "mode": "replace", "based_on": 0, "body": "third"})
	verbtest.Want(t, zero, obs.BadRequest)
	if n := e.note("general/a"); n.Body != "second" {
		t.Fatalf("%+v", n)
	}
}
