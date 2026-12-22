package ruleop

import (
	"context"
	"database/sql"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/note"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb/verbtest"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/rules"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

var update = flag.Bool("update", false, "rewrite the golden files in testdata/")

// library stands in for the library verb, which lists Op among its ops.
var library = verb.Verb{Name: "library", Ops: []verb.Op{Op}}

type env struct {
	*verbtest.World
	lib, sales workspace.Credential
}

func newEnv(t *testing.T) *env {
	w := verbtest.New(t)
	return &env{World: w,
		lib:   w.Redeem("librarian-bot", store.KindBot, store.RankLibrarian),
		sales: w.Redeem("sales-bot", store.KindBot, store.RankWorking)}
}

func (e *env) rule(cred workspace.Credential, args verb.Args) answer.Answer {
	e.T.Helper()
	return e.Do(e.A, cred, library, "rule", args)
}

func (e *env) note(cred workspace.Credential, op string, args verb.Args) answer.Answer {
	e.T.Helper()
	a := e.Do(e.A, cred, note.Verb, op, args)
	verbtest.Want(e.T, a, obs.OK)
	return a
}

func (e *env) inForce() []rules.Rule {
	return verbtest.Read(e.World, func(ctx context.Context, conn *sql.Conn) ([]rules.Rule, error) {
		return rules.InForce(ctx, conn)
	})
}

func has(t *testing.T, text string, wants ...string) {
	t.Helper()
	for _, w := range wants {
		if !strings.Contains(text, w) {
			t.Errorf("missing %q in:\n%s", w, text)
		}
	}
}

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

func TestAddingARuleReportsExistingBreakersAndChangesNothingElse(t *testing.T) {
	e := newEnv(t)
	e.note(e.sales, "write", verb.Args{"path": "general/reports/a", "body": "# Draft\n"})
	e.note(e.sales, "write", verb.Args{"path": "general/reports/b", "body": "## Summary\nok\n"})
	e.note(e.sales, "write", verb.Args{"path": "general/reports/old/c", "body": "nothing\n"})
	e.note(e.sales, "write", verb.Args{"path": "general/elsewhere", "body": "nothing\n"})
	add := verb.Args{"action": "add", "on": "general/reports/", "kind": "headings", "headings": "Summary",
		"statement": "Every report opens with a summary."}

	dry := e.rule(e.lib, with(add, "dry_run", true))
	verbtest.Want(t, dry, obs.OK)
	golden(t, "rule_add_dry", dry.Render())
	has(t, dry.Render(), "existing notes that would break it: 2", "general/reports/a: the text has no heading \"Summary\".",
		"existing notes: 3 notes under general/reports/, 2 would break it (listed above); they are not changed or refused")
	if len(e.inForce()) != 0 {
		t.Fatal("a dry run adds nothing")
	}

	a := e.rule(e.lib, add)
	verbtest.Want(t, a, obs.OK)
	has(t, a.Render(), "did:        library rule add  Rule 1 on folder general/reports/", "undo:       library op=rule action=remove id=1")
	if rs := e.inForce(); len(rs) != 1 || rs[0].MadeBy != "p_librarian-bot" || rs[0].Statement != "Every report opens with a summary." {
		t.Fatalf("%+v", rs)
	}
	refused := e.Do(e.A, e.sales, note.Verb, "edit", verb.Args{"path": "general/reports/a", "edits": []any{map[string]any{"old": "Draft", "new": "Draft 2"}}})
	verbtest.Want(t, refused, obs.RuleBroken)
	e.note(e.sales, "edit", verb.Args{"path": "general/elsewhere", "edits": []any{map[string]any{"old": "nothing", "new": "still nothing"}}})

	dup := e.rule(e.lib, add)
	verbtest.Want(t, dup, obs.Conflict)
	has(t, dup.Render(), "Rule 1 on folder general/reports/ already requires headings \"Summary\".")

	list := e.rule(e.lib, verb.Args{"action": "list", "on": "general/reports/old/"}).Render()
	has(t, list, "Rules that apply to folder general/reports/old/: 1", "Rule 1 · on folder general/reports/ · headings:")
	none := e.rule(e.lib, verb.Args{"action": "list", "on": "general/other/"}).Render()
	has(t, none, "no Rules that apply to folder general/other/")

	rm := e.rule(e.lib, verb.Args{"action": "remove", "id": 1})
	verbtest.Want(t, rm, obs.OK)
	has(t, rm.Render(), "did:        library rule remove  Rule 1 on folder general/reports/",
		`undo:       library op=rule action=add on=general/reports/ kind=headings headings=Summary statement="Every report opens with a summary."`)
	verbtest.Want(t, e.rule(e.lib, verb.Args{"action": "remove", "id": 1}), obs.NotFound)
	if len(e.inForce()) != 0 {
		t.Fatal("removed")
	}
}

func TestASourcesRuleIsCheckedAgainstStoredLineage(t *testing.T) {
	e := newEnv(t)
	e.note(e.sales, "write", verb.Args{"path": "general/a", "body": "x"})
	e.note(e.sales, "write", verb.Args{"path": "general/b", "body": "y", "sources": []any{"general/a"}})
	a := e.rule(e.lib, verb.Args{"action": "add", "on": "area:general", "kind": "sources", "dry_run": true})
	verbtest.Want(t, a, obs.OK)
	has(t, a.Render(), "2 notes under general/, 1 would break it", "general/a: this note has no declared sources",
		`new Rule: sources, at least 1 source; says "Anything filed here names at least 1 source." (written for you`)
}

func TestWhoMayAttachRulesAndWhere(t *testing.T) {
	e := newEnv(t)
	cos := e.Redeem("chief", store.KindBot, store.RankChiefOfStaff)
	lib := verb.Args{"action": "add", "on": "library/", "kind": "title"}
	verbtest.Want(t, e.rule(e.sales, lib), obs.RankRequired)
	verbtest.Want(t, e.rule(e.sales, verb.Args{"action": "list"}), obs.RankRequired)
	verbtest.Want(t, e.rule(e.lib, lib), obs.OK)
	verbtest.Want(t, e.rule(cos, verb.Args{"action": "add", "on": "library/", "kind": "max_size", "bytes": 4096}), obs.OK)
	verbtest.Want(t, e.rule(workspace.Credential{HumanID: "sb-human"}, verb.Args{"action": "add", "on": "library/", "kind": "refs_resolve"}), obs.OK)

	cases := []struct {
		args verb.Args
		code obs.Code
		want string
	}{
		{verb.Args{"action": "add", "on": "table:leads", "kind": "title"}, obs.BadRequest, "must be a table kind"},
		{verb.Args{"action": "add", "on": "table:leads", "kind": "no_delete"}, obs.NotFound, "There is no table named leads."},
		{verb.Args{"action": "add", "on": "general/", "kind": "unique", "columns": "a"}, obs.BadRequest, "write on=table:<name>"},
		{verb.Args{"action": "add", "on": "area:nowhere", "kind": "title"}, obs.NotFound, "There is no area named nowhere."},
		{verb.Args{"action": "add", "on": "general", "kind": "title"}, obs.BadRequest, "must be a folder ending in /"},
		{verb.Args{"action": "add", "on": "general/", "kind": "shape"}, obs.BadRequest, "argument kind must be one of"},
		{verb.Args{"action": "add", "on": "general/", "kind": "name"}, obs.BadRequest, "pattern is required"},
		{verb.Args{"action": "drop"}, obs.BadRequest, "add, list or remove"},
		{verb.Args{"action": "remove"}, obs.BadRequest, "id is required"},
	}
	for _, c := range cases {
		a := e.rule(e.lib, c.args)
		verbtest.Want(t, a, c.code)
		has(t, a.Render(), c.want)
	}
}

func with(a verb.Args, k string, v any) verb.Args {
	out := verb.Args{}
	for key, val := range a {
		out[key] = val
	}
	out[k] = v
	return out
}
