package issue

import (
	"context"
	"fmt"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/markdown"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/roster"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/refs"
	"github.com/rafritts/veratheon-tyrant/internal/rules"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// verdict is what the Rules on issues said about an issue's title and text.
type verdict struct {
	results []rules.Result
	declare string
}

// checkRules runs the Rules in force on issues/ (on the folder or on area
// issues) against an issue's title and text, as item kind issue at path
// issues/<n>. A Rule on another folder never reaches an issue.
func checkRules(ctx context.Context, tx *workspace.Tx, id int64, title, body string, found []refs.Target, declare string) (verdict, error) {
	v := verdict{declare: declare}
	all, err := rules.InForce(ctx, tx.Conn)
	if err != nil || len(all) == 0 {
		return v, err
	}
	var mine []rules.Rule
	for _, r := range all {
		if (r.On.Kind == rules.OnArea && r.On.Name == store.AreaIssues) || (r.On.Kind == rules.OnFolder && strings.HasPrefix(r.On.Name, store.FolderIssue)) {
			mine = append(mine, r)
		}
	}
	if len(mine) == 0 {
		return v, nil
	}
	areas, err := rules.Areas(ctx, tx.Conn)
	if err != nil {
		return v, err
	}
	it := rules.Item{Kind: "issue", Path: Path(id), Title: title, Body: body}
	for _, h := range markdown.Outline(body) {
		it.Headings = append(it.Headings, h.Text)
	}
	for _, t := range found {
		r := rules.Ref{Text: t.Ref.String(), Exists: t.What != refs.Missing}
		if len(t.Nearest) > 0 {
			r.Nearest = t.Nearest[0]
		}
		it.Refs = append(it.Refs, r)
	}
	v.results = rules.Check(mine, areas, it)
	return v, nil
}

func (v verdict) stops() bool { return v.declare == "" && len(rules.BrokenOnes(v.results)) > 0 }

// record stores one declaration per broken Rule. A dry run records nothing.
func (v verdict) record(ctx context.Context, tx *workspace.Tx, op string, i store.Issue) error {
	if tx.DryRun || v.declare == "" {
		return nil
	}
	for _, r := range rules.BrokenOnes(v.results) {
		if _, err := rules.Declare(ctx, tx.Conn, rules.Declaration{
			RuleID: r.Rule.ID, PrincipalID: tx.Caller.ID, At: tx.Now, Reason: v.declare,
			ItemKind: "issue", ItemID: i.ID, Item: Path(i.ID), Version: i.Version,
			Verb: "issue", Op: op, Wrong: r.Wrong,
		}); err != nil {
			return err
		}
	}
	return nil
}

// finding is the Rules part of the checked: line.
func (v verdict) finding(dryRun bool) string {
	broken := len(rules.BrokenOnes(v.results)) > 0
	return rules.Finding(v.results, broken && v.declare != "", !dryRun)
}

// refusal answers a change a Rule stops: what it says, what is wrong, and
// the same call with declare= to break it on purpose. Its Data is the
// broken Rules.
func (v verdict) refusal(people *roster.People, again answer.Call) (answer.Answer, error) {
	broken := rules.BrokenOnes(v.results)
	var b strings.Builder
	var missing []string
	for _, res := range broken {
		r := res.Rule
		missing = append(missing, fmt.Sprintf("Rule %d on %s (%s)", r.ID, r.On, r.Kind))
		fmt.Fprintf(&b, "Rule %d · on %s · set by %s\n  says:        %q\n  wrong:       %s\n  to satisfy:  %s\n",
			r.ID, r.On, people.Name(r.MadeBy), r.Statement, res.Wrong, res.Fix.Text)
	}
	again.Args = append(again.Args, answer.Arg{Name: "declare", Value: "<why this must break the Rule>"})
	fmt.Fprintf(&b, "to break it on purpose: %s (your reason is recorded for the librarian)", again)
	return answer.Answer{
		Refusal: &answer.Refusal{Code: obs.RuleBroken, Why: "This would break a Rule on issues. Nothing was changed.", Missing: strings.Join(missing, "; "), Fix: &again},
		Body:    b.String(),
	}.WithData(broken)
}
