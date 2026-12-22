package queue

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/limits"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/comment"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/grantcheck"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/markdown"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/roster"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/refs"
	"github.com/rafritts/veratheon-tyrant/internal/rules"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// verdict is what the Rules on a queue said about one item's content.
type verdict struct {
	results []rules.Result
	declare string
	refs    []refs.Target
	finding string // the references part of the checked: line
}

// checkItem reads an item's references and runs the Rules in force on its
// queue (on queues/<name>/, on queues/, or on area queues) against its
// title and payload, as item kind "item" at path queues/<name>/<id>. A
// Rule on any other folder never reaches an item.
func checkItem(ctx context.Context, tx *workspace.Tx, gate *grantcheck.Gate, queue string, id int64, title, payload, declare string) (verdict, error) {
	v := verdict{declare: declare}
	t, err := comment.ReadText(ctx, tx, gate, title+"\n"+payload, limits.CommentRefs)
	if err != nil {
		return v, err
	}
	v.refs, v.finding = t.Found, t.Finding
	all, err := rules.InForce(ctx, tx.Conn)
	if err != nil || len(all) == 0 {
		return v, err
	}
	path := Path(queue, id)
	var mine []rules.Rule
	for _, r := range all {
		if (r.On.Kind == rules.OnArea && r.On.Name == store.AreaQueues) || (r.On.Kind == rules.OnFolder && strings.HasPrefix(path, r.On.Name)) {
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
	it := rules.Item{Kind: "item", Path: path, Title: title, Body: payload}
	for _, h := range markdown.Outline(payload) {
		it.Headings = append(it.Headings, h.Text)
	}
	for _, t := range t.Found {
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
func (v verdict) record(ctx context.Context, tx *workspace.Tx, op string, id int64, queue string) error {
	if tx.DryRun || v.declare == "" {
		return nil
	}
	for _, r := range rules.BrokenOnes(v.results) {
		if _, err := rules.Declare(ctx, tx.Conn, rules.Declaration{
			RuleID: r.Rule.ID, PrincipalID: tx.Caller.ID, At: tx.Now, Reason: v.declare,
			ItemKind: "item", ItemID: id, Item: Path(queue, id), Version: 1,
			Verb: "queue", Op: op, Wrong: r.Wrong,
		}); err != nil {
			return err
		}
	}
	return nil
}

// rulesFinding is the Rules part of the checked: line.
func (v verdict) rulesFinding(dryRun bool) string {
	broken := len(rules.BrokenOnes(v.results)) > 0
	return rules.Finding(v.results, broken && v.declare != "", !dryRun)
}

// keepRefs records what an item's text referenced, for backlinks.
func keepRefs(ctx context.Context, tx *workspace.Tx, id int64, found []refs.Target) error {
	var rs []store.WorkRef
	for _, t := range found {
		kind, key := refKey(t)
		if kind == "" {
			continue
		}
		rs = append(rs, store.WorkRef{FromKind: "item", FromID: id, Written: t.Ref.String(), Text: t.Ref.Written(), ToKind: kind, ToKey: key, At: tx.Now})
	}
	return store.AddWorkRefs(ctx, tx.Conn, rs)
}

func refKey(t refs.Target) (kind, key string) {
	switch t.What {
	case refs.Principal:
		return "principal", t.Principal.ID
	case refs.Group:
		return "group", t.Group.Name
	case refs.Note:
		return "note", strconv.FormatInt(t.Note.ID, 10)
	case refs.Doc:
		return "doc", strconv.FormatInt(t.Doc.ID, 10)
	case refs.Table:
		return "table", t.Table
	case refs.Row:
		return "row", t.Table + "/" + t.RowID
	case refs.Issue:
		return "issue", strconv.FormatInt(t.Issue.ID, 10)
	case refs.Queue:
		return "queue", t.Queue.Name
	case refs.Item:
		return "item", strconv.FormatInt(t.Item.ID, 10)
	}
	return "", ""
}

// refusal is what a stopping verdict says, one line per Rule, for the
// answer's body; again is the same call with declare= to break it on
// purpose. Its Data is the broken Rules.
func (v verdict) refusal(people *roster.People, queue, what string, again answer.Call) (answer.Answer, error) {
	var b strings.Builder
	var missing []string
	for _, res := range rules.BrokenOnes(v.results) {
		r := res.Rule
		missing = append(missing, fmt.Sprintf("Rule %d on %s (%s)", r.ID, r.On, r.Kind))
		fmt.Fprintf(&b, "Rule %d · on %s · set by %s\n  says:        %q\n  wrong:       %s\n  to satisfy:  %s\n",
			r.ID, r.On, people.Name(r.MadeBy), r.Statement, res.Wrong, res.Fix.Text)
	}
	again.Args = append(again.Args, answer.Arg{Name: "declare", Value: "<why this must break the Rule>"})
	fmt.Fprintf(&b, "to break it on purpose: %s (your reason is recorded for the librarian)", again)
	return answer.Answer{
		Refusal: &answer.Refusal{Code: obs.RuleBroken, Why: fmt.Sprintf("This would break a Rule on queue %s. Nothing was %s.", queue, what),
			Missing: strings.Join(missing, "; "), Fix: &again},
		Body: b.String(),
	}.WithData(rules.BrokenOnes(v.results))
}
