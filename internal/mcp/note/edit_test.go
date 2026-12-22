package note

import (
	"strings"
	"testing"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb/verbtest"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

const memo = "# Memo\nThe price is 40.\nShip on Friday.\nTODO\nAsk finance.\nTODO\n"

func TestEditAppliesAStackOfReplacements(t *testing.T) {
	e := newEnv(t)
	e.ok(e.sales, "write", verb.Args{"path": "general/memo", "body": memo})
	a := e.ok(e.finance, "edit", verb.Args{"path": "general/memo", "edits": edits("40", "45", "Ship on Friday.", "Ship on Monday.\nTell the client.")})
	has(t, a.Render(),
		"did:        note edit  general/memo  (version 2)",
		"changed:    2 of 2 replacements applied · 3 lines added, 2 removed",
		"undo:       note op=undo path=general/memo",
		"recent:     sales-bot changed this note just now (version 1)")
	if got := e.note("general/memo").Body; !strings.Contains(got, "price is 45") || !strings.Contains(got, "Tell the client.") {
		t.Fatalf("%q", got)
	}
}

func TestEditIsAllOrNone(t *testing.T) {
	e := newEnv(t)
	e.ok(e.sales, "write", verb.Args{"path": "general/memo", "body": memo})
	a := e.do(e.sales, "edit", verb.Args{"path": "general/memo", "edits": edits("40", "45", "TODO", "DONE")})
	verbtest.Want(t, a, obs.Conflict)
	golden(t, "edit_ambiguous", a.Render())
	has(t, a.Render(),
		"1 of 2 edits did not apply, so nothing was changed.",
		"edit 2: old text appears 2 times; it must appear exactly once; found at lines 4, 6.",
		"fix:     note op=read path=general/memo lines=1-9")
	if e.note("general/memo").Version != 1 {
		t.Fatal("nothing may be applied")
	}

	miss := e.do(e.sales, "edit", verb.Args{"path": "general/memo", "edits": edits("Ship on Fridy.", "x")})
	verbtest.Want(t, miss, obs.Conflict)
	has(t, miss.Render(), "edit 1: old text is not in the note; the closest current text:", "line 3 | Ship on Friday.")

	spaces := e.do(e.sales, "edit", verb.Args{"path": "general/memo", "edits": edits("The price  is 40.", "x")})
	has(t, spaces.Render(), "it matches if spaces and line breaks are ignored")
}

func TestEditPartialAppliesWhatMatches(t *testing.T) {
	e := newEnv(t)
	e.ok(e.sales, "write", verb.Args{"path": "general/memo", "body": memo})
	a := e.ok(e.sales, "edit", verb.Args{"path": "general/memo", "partial": true, "edits": edits("40", "45", "TODO", "DONE", "nowhere", "x")})
	has(t, a.Render(),
		"changed:    1 of 3 replacements applied",
		"not applied:\nedit 2: old text appears 2 times",
		"edit 3: old text is not in the note")
	if got := e.note("general/memo"); got.Version != 2 || !strings.Contains(got.Body, "45") {
		t.Fatalf("%+v", got)
	}
	none := e.do(e.sales, "edit", verb.Args{"path": "general/memo", "partial": "true", "edits": edits("nowhere", "x")})
	verbtest.Want(t, none, obs.Conflict)
	has(t, none.Render(), "None of the edits applied")
}

func TestEditArguments(t *testing.T) {
	e := newEnv(t)
	e.ok(e.sales, "write", verb.Args{"path": "general/memo", "body": memo})
	// Some platforms send a list as a JSON string.
	e.ok(e.sales, "edit", verb.Args{"path": "general/memo", "edits": `[{"old": "40", "new": "41"}]`})
	for name, args := range map[string]verb.Args{
		"no edits":    {"path": "general/memo", "edits": []any{}},
		"empty old":   {"path": "general/memo", "edits": edits("", "x")},
		"not objects": {"path": "general/memo", "edits": []any{"40"}},
		"bad json":    {"path": "general/memo", "edits": `[{`},
	} {
		t.Run(name, func(t *testing.T) { verbtest.Want(t, e.do(e.sales, "edit", args), obs.BadRequest) })
	}
	nf := e.do(e.sales, "edit", verb.Args{"path": "general/mem", "edits": edits("a", "b")})
	verbtest.Want(t, nf, obs.NotFound)
	has(t, nf.Render(), "closest: general/memo")
}

// Two bots on two machines change one note at once. Edits to different
// lines both land; a replace that collides is refused with the fix.
func TestTwoBotsEditOneNoteConcurrently(t *testing.T) {
	e := newEnv(t)
	e.ok(e.sales, "write", verb.Args{"path": "general/memo", "body": memo})
	done := make(chan struct{})
	var first, second string
	go func() {
		defer close(done)
		first = e.on(e.A, e.sales, "edit", verb.Args{"path": "general/memo", "edits": edits("40", "45")}).Render()
	}()
	second = e.on(e.B, e.finance, "edit", verb.Args{"path": "general/memo", "edits": edits("Ask finance.", "Finance agreed.")}).Render()
	<-done
	for _, s := range []string{first, second} {
		if !strings.Contains(s, "1 of 1 replacements applied") {
			t.Fatalf("both edits land:\n%s", s)
		}
	}
	got := e.note("general/memo")
	if got.Version != 3 || !strings.Contains(got.Body, "45") || !strings.Contains(got.Body, "Finance agreed.") {
		t.Fatalf("%+v", got)
	}

	// Both read version 3; both replace the whole text concurrently.
	e.Clock.Advance(time.Minute)
	base := got.Body
	results := make(chan string, 2)
	write := func(m verbtest.Machine, who string, old, repl string) {
		cred := e.sales
		if who == "finance" {
			cred = e.finance
		}
		a := e.on(m, cred, "write", verb.Args{"path": "general/memo", "based_on": 3, "body": strings.Replace(base, old, repl, 1)})
		results <- string(a.Code()) + "\n" + a.Render()
	}
	go write(e.A, "sales", "# Memo", "# Memo for the client")
	go write(e.B, "finance", "Finance agreed.", "Finance agreed twice.")
	r1, r2 := <-results, <-results
	if !strings.HasPrefix(r1, "ok") || !strings.HasPrefix(r2, "ok") {
		t.Fatalf("non-colliding replaces both land:\n%s\n%s", r1, r2)
	}

	go write(e.A, "sales", "Ship on Friday.", "Ship on Sunday.")
	go write(e.B, "finance", "Ship on Friday.", "Ship on Tuesday.")
	r1, r2 = <-results, <-results
	oks, conflicts := 0, 0
	for _, r := range []string{r1, r2} {
		switch {
		case strings.HasPrefix(r, "ok"):
			oks++
		case strings.HasPrefix(r, "conflict"):
			conflicts++
			has(t, r, "changed the same lines you did", "fix:     note op=read path=general/memo")
		}
	}
	if body := e.note("general/memo").Body; !strings.Contains(body, "# Memo for the client") || !strings.Contains(body, "Finance agreed twice.") {
		t.Fatalf("the non-colliding replaces are both in the note: %q", body)
	}
	if oks != 1 || conflicts != 1 {
		t.Fatalf("colliding replaces: one lands, one is refused:\n%s\n%s", r1, r2)
	}
}
