package doc

import (
	"context"
	"fmt"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/itempath"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/markdown"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/rules"
	"github.com/rafritts/veratheon-tyrant/internal/store"
)

// verdict is what the Rules that apply said about one change.
type verdict struct {
	results  []rules.Result
	declare  string
	recorded []int64
	none     string // set when no Rules were checked, saying why
}

// check runs every Rule in force at the doc's path against what is about
// to be stored. A doc is checked as kind "doc": its description stands for
// a title and its extracted text for the text. sources is how many it will
// have declared once the change is stored.
func (s *session) check(ctx context.Context, d store.Doc, sources int) (verdict, error) {
	all, err := rules.InForce(ctx, s.tx.Conn)
	if err != nil {
		return verdict{}, err
	}
	v := verdict{declare: s.declare}
	if len(all) == 0 {
		return v, nil
	}
	areas, err := rules.Areas(ctx, s.tx.Conn)
	if err != nil {
		return verdict{}, err
	}
	it := rules.Item{Kind: "doc", Path: d.Path, Title: d.Description, Body: d.Text, Sources: sources}
	for _, h := range markdown.Outline(d.Text) {
		it.Headings = append(it.Headings, h.Text)
	}
	v.results = rules.Check(all, areas, it)
	return v, nil
}

func (v verdict) stops() bool { return v.declare == "" && len(rules.BrokenOnes(v.results)) > 0 }

// record stores one declaration per broken Rule, naming the version the
// change made. A dry run records nothing.
func (v *verdict) record(ctx context.Context, s *session, op string, saved store.Doc) error {
	if s.tx.DryRun || v.declare == "" {
		return nil
	}
	for _, r := range rules.BrokenOnes(v.results) {
		id, err := rules.Declare(ctx, s.tx.Conn, rules.Declaration{
			RuleID: r.Rule.ID, PrincipalID: s.tx.Caller.ID, At: s.tx.Now, Reason: v.declare,
			ItemKind: "doc", ItemID: saved.ID, Item: saved.Path, Version: saved.Version,
			Verb: "doc", Op: op, Wrong: r.Wrong,
		})
		if err != nil {
			return err
		}
		v.recorded = append(v.recorded, id)
	}
	return nil
}

func (v verdict) finding(dryRun bool) string {
	if v.none != "" {
		return v.none
	}
	broken := len(rules.BrokenOnes(v.results)) > 0
	s := rules.Finding(v.results, broken && v.declare != "", !dryRun)
	if v.declare != "" && !broken {
		s += " (declare was not needed; nothing recorded)"
	}
	return s
}

// lead is the sentence a declared change puts before its block.
func (v verdict) lead(dryRun bool) string {
	broken := rules.BrokenOnes(v.results)
	if v.declare == "" || len(broken) == 0 {
		return ""
	}
	recorded := "is recorded for the librarian"
	if dryRun {
		recorded = "would be recorded for the librarian"
	}
	if len(broken) == 1 {
		r := broken[0].Rule
		s := fmt.Sprintf("Rule %d on %s is broken on purpose (%s); your reason %s", r.ID, r.On, r.Requires(), recorded)
		if len(v.recorded) == 1 {
			s += fmt.Sprintf(" as declaration %d", v.recorded[0])
		}
		return s + "."
	}
	return fmt.Sprintf("%d Rules are broken on purpose (%s); your reason %s.", len(broken), ruleIDs(broken), recorded)
}

// refusal is the answer to a change a Rule stops: which Rule, where, who
// set it, what is wrong, the call that would satisfy it and the call that
// breaks it on purpose.
func (v verdict) refusal(s *session, path string) answer.Answer {
	broken := rules.BrokenOnes(v.results)
	var why string
	if len(broken) == 1 {
		r := broken[0].Rule
		why = fmt.Sprintf("This would break Rule %d on %s, set by %s: %q Nothing was changed.", r.ID, r.On, s.people.Name(r.MadeBy), r.Statement)
	} else {
		why = fmt.Sprintf("This would break %d Rules here (%s). Nothing was changed.", len(broken), ruleIDs(broken))
	}
	var missing []string
	var b strings.Builder
	for _, res := range broken {
		r := res.Rule
		missing = append(missing, fmt.Sprintf("Rule %d on %s (%s)", r.ID, r.On, r.Kind))
		fmt.Fprintf(&b, "Rule %d · on %s · set by %s %s\n", r.ID, r.On, s.who(r.MadeBy), s.ago(r.MadeAt))
		fmt.Fprintf(&b, "  says:        %q\n", r.Statement)
		fmt.Fprintf(&b, "  wrong:       %s\n", res.Wrong)
		fmt.Fprintf(&b, "  to satisfy:  %s\n", res.Fix.Text)
	}
	declare := s.again.with("declare", "<why this must break the Rule>")
	fmt.Fprintf(&b, "to break it on purpose: %s (your reason is recorded for the librarian)", declare)
	if s.tx.DryRun {
		b.WriteString("\n" + dryRunLead)
	}
	fix := declare
	for _, res := range broken {
		if arg, ok := s.again.argFor[res.Fix.Arg]; ok {
			fix = s.again.with(arg, res.Fix.Value)
			break
		}
	}
	return answer.Answer{
		Refusal: &answer.Refusal{Code: obs.RuleBroken, Why: why, Missing: strings.Join(missing, "; "), Fix: &fix},
		Body:    b.String(),
		Next:    []answer.Call{answer.LookAt(itempath.FolderOf(path))},
	}
}

func ruleIDs(rs []rules.Result) string {
	parts := make([]string, len(rs))
	for i, r := range rs {
		parts[i] = fmt.Sprintf("Rule %d on %s", r.Rule.ID, r.Rule.On)
	}
	return strings.Join(parts, ", ")
}
