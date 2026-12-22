package note

import (
	"context"
	"database/sql"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb/verbtest"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/rules"
	"github.com/rafritts/veratheon-tyrant/internal/storage"
	"github.com/rafritts/veratheon-tyrant/internal/storage/memstore"
	"github.com/rafritts/veratheon-tyrant/internal/store"
)

// addRule attaches a Rule as librarian-bot would.
func (e *env) addRule(on rules.On, kind rules.Kind, p rules.Params, statement string) int64 {
	e.T.Helper()
	np, err := rules.Normalize(kind, p)
	if err != nil {
		e.T.Fatal(err)
	}
	if statement == "" {
		statement = rules.DefaultStatement(kind, np)
	}
	var id int64
	e.Setup(func(ctx context.Context, conn *sql.Conn, now time.Time) error {
		r, err := rules.Insert(ctx, conn, rules.Rule{On: on, Kind: kind, Params: np, Statement: statement, MadeBy: "p_librarian-bot", MadeAt: now})
		id = r.ID
		return err
	})
	return id
}

func (e *env) declarations() []rules.Declaration {
	e.T.Helper()
	return verbtest.Read(e.World, func(ctx context.Context, conn *sql.Conn) ([]rules.Declaration, error) {
		return rules.Declarations(ctx, conn, 100)
	})
}

func newRulesEnv(t *testing.T) *env {
	e := newEnv(t)
	e.librarian = e.Redeem("librarian-bot", store.KindBot, store.RankLibrarian)
	e.Setup(func(ctx context.Context, conn *sql.Conn, now time.Time) error {
		return store.InsertArea(ctx, conn, store.Area{Name: "finance", Purpose: "money", Folder: "finance/", CreatedAt: now})
	})
	return e
}

var reports = rules.On{Kind: rules.OnFolder, Name: "general/reports/"}

func TestABrokenRuleRefusesAndChangesNothing(t *testing.T) {
	e := newRulesEnv(t)
	id := e.addRule(reports, rules.Sources, rules.Params{}, "Anything filed here must cite its sources.")
	e.Clock.Advance(5 * time.Minute)

	a := e.do(e.sales, "write", verb.Args{"path": "general/reports/q3", "body": "# Q3\nRevenue rose.\n"})
	verbtest.Want(t, a, obs.RuleBroken)
	text := a.Render()
	golden(t, "rule_refused", text)
	has(t, text,
		`This would break Rule 1 on folder general/reports/, set by librarian-bot: "Anything filed here must cite its sources." Nothing was changed.`,
		"missing: Rule 1 on folder general/reports/ (sources)",
		`fix:     note op=write path=general/reports/q3 body=… sources="<what this was made from>"`,
		"wrong:       this note has no declared sources; the Rule needs at least 1 source.",
		`to break it on purpose: note op=write path=general/reports/q3 body=… declare="<why this must break the Rule>"`)
	if e.exists("general/reports/q3") {
		t.Fatal("a broken Rule changes nothing")
	}
	rows := verbtest.Read(e.World, func(ctx context.Context, conn *sql.Conn) ([]store.LogEntry, error) {
		return store.LogRows(ctx, conn, 100)
	})
	logged := false
	for _, r := range rows {
		if r.Op == "write" && r.Outcome == "refused" && r.Code == string(obs.RuleBroken) && r.Missing == "Rule 1 on folder general/reports/ (sources)" {
			logged = true
		}
	}
	if !logged {
		t.Fatal("the refusal is logged with the Rule named")
	}

	ok := e.ok(e.sales, "write", verb.Args{"path": "general/reports/q3", "body": "# Q3\n", "sources": []any{"the October call"}})
	has(t, ok.Render(), "Rules: 1 checked, ok", "sources: 1 declared")

	// An edit names no sources, but the note has one stored, so it holds.
	edited := e.ok(e.sales, "edit", verb.Args{"path": "general/reports/q3", "edits": edits("# Q3", "# Q3 final")})
	has(t, edited.Render(), "Rules: 1 checked, ok", "sources: 1 declared")
	if id != 1 {
		t.Fatal(id)
	}
}

func TestDeclareAppliesTheWriteAndRecordsOneDeclaration(t *testing.T) {
	e := newRulesEnv(t)
	e.addRule(reports, rules.Sources, rules.Params{}, "Anything filed here must cite its sources.")
	e.addRule(reports, rules.Title, rules.Params{}, "")
	args := verb.Args{"path": "general/reports/q3", "title": "Q3", "body": "# Q3\n", "declare": "first draft; sources come with the audit"}

	dry := e.do(e.sales, "write", with(args, "dry_run", true))
	verbtest.Want(t, dry, obs.OK)
	has(t, dry.Render(), dryRunLead, "Rules: 2 checked, 1 broken, declared (reason would be recorded)")
	if len(e.declarations()) != 0 || e.exists("general/reports/q3") {
		t.Fatal("a dry run records nothing")
	}

	// The first upload is refused, so the op runs again on a fresh copy:
	// still exactly one declaration.
	var slipped atomic.Int32
	e.Store.OnCall(func(c memstore.Call) {
		if c.Op != memstore.OpPut || c.After || c.Key != storage.CurrentKey(verbtest.WorkspaceID) || !slipped.CompareAndSwap(0, 1) {
			return
		}
		if got := e.on(e.B, e.finance, "write", verb.Args{"path": "general/other", "body": "x"}); got.Refused() {
			t.Errorf("other machine: %s", got.Render())
		}
	})
	a := e.do(e.sales, "write", args)
	e.Store.OnCall(nil)
	verbtest.Want(t, a, obs.OK)
	if slipped.Load() != 1 {
		t.Fatal("the upload was not refused once")
	}
	text := a.Render()
	golden(t, "rule_declared", text)
	has(t, text,
		"Rule 1 on folder general/reports/ is broken on purpose (at least 1 source); your reason is recorded for the librarian as declaration 1.",
		"checked:    Rules: 2 checked, 1 broken, declared (reason recorded)")
	ds := e.declarations()
	if len(ds) != 1 {
		t.Fatalf("want one declaration, got %+v", ds)
	}
	d := ds[0]
	if d.RuleID != 1 || d.PrincipalID != "p_sales-bot" || d.Reason != "first draft; sources come with the audit" ||
		d.Item != "general/reports/q3" || d.Version != 1 || d.Op != "write" || !d.At.Equal(e.Clock.Now()) ||
		!strings.Contains(d.Wrong, "has no declared sources") {
		t.Fatalf("%+v", d)
	}

	// An edit is checked against the stored lineage: still none, so it is
	// refused, and the fix declares sources first.
	refused := e.do(e.sales, "edit", verb.Args{"path": "general/reports/q3", "edits": edits("# Q3", "# Q3 draft")})
	verbtest.Want(t, refused, obs.RuleBroken)
	has(t, refused.Render(), `fix:     source op=declare item=general/reports/q3 sources="<what this was made from>"`)

	// declare where nothing is broken records nothing and says so.
	e.ok(e.sales, "write", verb.Args{"path": "general/reports/q3", "mode": "append", "body": "audit", "sources": []any{"the audit"}})
	fine := e.ok(e.sales, "edit", verb.Args{"path": "general/reports/q3", "edits": edits("# Q3", "# Q3 draft"), "declare": "just in case"})
	has(t, fine.Render(), "Rules: 2 checked, ok (declare was not needed; nothing recorded)", "sources: 1 declared")
	if len(e.declarations()) != 1 {
		t.Fatal("an unneeded declare records nothing")
	}
}

func TestEveryChangingOpIsChecked(t *testing.T) {
	e := newRulesEnv(t)
	e.ok(e.sales, "write", verb.Args{"path": "general/reports/q3", "body": "# Q3\nTODO\n"})
	e.ok(e.sales, "write", verb.Args{"path": "general/reports/q3", "based_on": 1, "body": "# Q3\nfinal\n"})
	e.ok(e.librarian, "write", verb.Args{"path": "general/q4", "body": "# Q4\nTODO\n"})
	e.addRule(rules.On{Kind: rules.OnFolder, Name: "general/"}, rules.Excludes, rules.Params{Text: "TODO"}, "Nothing unfinished is filed.")
	cases := []struct {
		op   string
		args verb.Args
		fix  string
	}{
		{"edit", verb.Args{"path": "general/reports/q3", "edits": edits("final", "TODO")}, "note op=edit path=general/reports/q3 edits=…"},
		{"write", verb.Args{"path": "general/reports/q3", "mode": "append", "body": "TODO"}, "note op=write path=general/reports/q3 mode=append body=…"},
		{"restore", verb.Args{"path": "general/reports/q3", "version": 1}, `note op=restore path=general/reports/q3 version=1 declare="<why this must break the Rule>"`},
		{"undo", verb.Args{"path": "general/reports/q3"}, `note op=undo path=general/reports/q3 declare="<why this must break the Rule>"`},
	}
	for _, c := range cases {
		t.Run(c.op, func(t *testing.T) {
			a := e.do(e.sales, c.op, c.args)
			verbtest.Want(t, a, obs.RuleBroken)
			has(t, a.Render(), `the text contains "TODO" once (first at line `, "fix:     "+c.fix)
			dry := e.do(e.sales, c.op, with(c.args, "dry_run", true))
			verbtest.Want(t, dry, obs.RuleBroken)
			has(t, dry.Render(), dryRunLead)
		})
	}
	if e.note("general/reports/q3").Version != 2 {
		t.Fatal("nothing changed")
	}
	// A move is checked where the note goes: an area Rule there.
	e.addRule(rules.On{Kind: rules.OnArea, Name: "finance"}, rules.Name, rules.Params{Pattern: "q?-*"}, "")
	mv := e.do(e.librarian, "move", verb.Args{"path": "general/q4", "to": "finance/q4", "based_on": 1})
	verbtest.Want(t, mv, obs.RuleBroken)
	has(t, mv.Render(), "Rule 2 on area finance", "the name q4 does not match q?-*.",
		`fix:     note op=move path=general/q4 to="finance/<a name matching q?-*>" based_on=1`)
}

func TestInheritedRulesAndTheCountOnTheCheckedLine(t *testing.T) {
	e := newRulesEnv(t)
	plain := e.ok(e.sales, "write", verb.Args{"path": "general/reports/a", "body": "x"})
	has(t, plain.Render(), "Rules: none apply here")
	e.addRule(rules.On{Kind: rules.OnFolder, Name: "general/"}, rules.MaxSize, rules.Params{Bytes: 100}, "")
	e.addRule(reports, rules.Headings, rules.Params{Headings: []string{"Summary"}}, "")
	e.addRule(rules.On{Kind: rules.OnFolder, Name: "general/elsewhere/"}, rules.Title, rules.Params{}, "")
	deep := e.ok(e.sales, "write", verb.Args{"path": "general/reports/2026/q1", "body": "## summary\nok\n"})
	has(t, deep.Render(), "Rules: 2 checked, ok")
	big := e.do(e.sales, "write", verb.Args{"path": "general/reports/2026/q2", "body": "# Notes\n" + strings.Repeat("x", 200)})
	verbtest.Want(t, big, obs.RuleBroken)
	has(t, big.Render(), "This would break 2 Rules here (Rule 1 on folder general/, Rule 2 on folder general/reports/). Nothing was changed.",
		"the text is 208 bytes; the Rule allows at most 100.", `the text has no heading "Summary".`)
	declared := e.ok(e.sales, "write", verb.Args{"path": "general/reports/2026/q2", "body": "# Notes\n" + strings.Repeat("x", 200), "declare": "raw import"})
	has(t, declared.Render(), "Rules: 2 broken, declared (reason recorded)", "2 Rules are broken on purpose")
	if len(e.declarations()) != 2 {
		t.Fatal("one declaration per broken Rule")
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

// A change made by rank where no Grant reaches says so on its receipt, in
// the words watch counts as an override; one a Grant allows does not. The
// two receipts were once the same, and a bot moving a team in could not
// tell its overrides from its Granted writes.
func TestAWriteByRankSaysItIsAnOverride(t *testing.T) {
	e := newRulesEnv(t)
	a := e.ok(e.librarian, "write", verb.Args{"path": "finance/plan", "body": "# Plan\n"})
	has(t, a.Render(), "by rank:    no Grant of yours covers write on finance/; your rank allowed it, recorded as an override")
	a = e.ok(e.sales, "write", verb.Args{"path": "general/notes", "body": "# Notes\n"})
	if strings.Contains(a.Render(), "by rank:") {
		t.Fatalf("a write a Grant allows was called an override:\n%s", a.Render())
	}
}
