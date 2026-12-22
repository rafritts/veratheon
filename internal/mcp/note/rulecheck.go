package note

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/lineage"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/itempath"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/markdown"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/refcheck"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/refs"
	"github.com/rafritts/veratheon-tyrant/internal/rules"
	"github.com/rafritts/veratheon-tyrant/internal/store"
)

// verdict is what the Rules that apply said about one change.
type verdict struct {
	results  []rules.Result
	declare  string
	recorded []int64 // declaration ids, once stored
	none     string  // set when no Rules were checked, saying why
}

// proposal is what a change is about to store, with its references and
// the sources it declares already resolved, so the Rules, the store and
// the report all work from the same answer.
type proposal struct {
	next    store.Note
	sources lineage.Plan
	found   []refs.Target
	skipped int
}

// propose resolves the references of what is about to be stored and the
// sources the change declares.
func (s *session) propose(ctx context.Context, next store.Note, sources []string) (proposal, error) {
	found, skipped, err := refcheck.Resolve(ctx, s.resolver(), next.Body)
	if err != nil {
		return proposal{}, err
	}
	from := lineage.Thing{Kind: "note"}
	if next.ID != 0 {
		from.Key = strconv.FormatInt(next.ID, 10)
	}
	plan, err := lineage.MakePlan(ctx, s.tx.Conn, s.resolver(), from, sources)
	return proposal{next: next, sources: plan, found: found, skipped: skipped}, err
}

// check runs every Rule in force that applies at the proposal's path.
func (s *session) check(ctx context.Context, p proposal) (verdict, error) {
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
	v.results = rules.Check(all, areas, RuleItem(p.next, p.found, p.sources.Total()))
	return v, nil
}

// RuleItem is a note as the Rule checker sees it, with its references
// already resolved and the number of sources it will have declared.
func RuleItem(n store.Note, found []refs.Target, sources int) rules.Item {
	it := rules.Item{Kind: "note", Path: n.Path, Title: n.Title, Body: n.Body, Sources: sources}
	for _, h := range markdown.Outline(n.Body) {
		it.Headings = append(it.Headings, h.Text)
	}
	for _, t := range found {
		r := rules.Ref{Text: t.Ref.String(), Exists: t.What != refs.Missing}
		if len(t.Nearest) > 0 {
			r.Nearest = t.Nearest[0]
		}
		it.Refs = append(it.Refs, r)
	}
	return it
}

// stops reports whether the change must be refused: a Rule is broken and
// the caller did not declare it.
func (v verdict) stops() bool { return v.declare == "" && len(rules.BrokenOnes(v.results)) > 0 }

// record stores one declaration per broken Rule, naming the version the
// write made. A dry run records nothing.
func (v *verdict) record(ctx context.Context, s *session, op string, saved store.Note) error {
	if s.tx.DryRun || v.declare == "" {
		return nil
	}
	for _, r := range rules.BrokenOnes(v.results) {
		id, err := rules.Declare(ctx, s.tx.Conn, rules.Declaration{
			RuleID: r.Rule.ID, PrincipalID: s.tx.Caller.ID, At: s.tx.Now, Reason: v.declare,
			ItemKind: "note", ItemID: saved.ID, Item: saved.Path, Version: saved.Version,
			Verb: "note", Op: op, Wrong: r.Wrong,
		})
		if err != nil {
			return err
		}
		v.recorded = append(v.recorded, id)
	}
	return nil
}

// finding is the Rules part of the checked: line.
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

// refusal is the answer to a change a Rule stops: which Rule, where it is
// attached, who set it, what exactly is wrong, the call that would satisfy
// it, and the call that breaks it on purpose. Its Data is the broken
// Rules.
func (v verdict) refusal(s *session, path string) (answer.Answer, error) {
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
		fmt.Fprintf(&b, "Rule %d · on %s · set by %s %s\n", r.ID, r.On, s.people.Who(s.tx, r.MadeBy), answer.Ago(s.tx.Now, r.MadeAt))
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
		// An op that cannot name sources is satisfied by declaring them
		// first, on a note that exists.
		if res.Fix.Arg == rules.FixSources && s.exists {
			fix = answer.C("source", "declare", "item", path, "sources", res.Fix.Value)
			break
		}
	}
	return answer.Answer{
		Refusal: &answer.Refusal{Code: obs.RuleBroken, Why: why, Missing: strings.Join(missing, "; "), Fix: &fix},
		Body:    b.String(),
		Next:    []answer.Call{answer.LookAt(itempath.FolderOf(path))},
	}.WithData(broken)
}

func ruleIDs(rs []rules.Result) string {
	parts := make([]string, len(rs))
	for i, r := range rs {
		parts[i] = fmt.Sprintf("Rule %d on %s", r.Rule.ID, r.Rule.On)
	}
	return strings.Join(parts, ", ")
}
