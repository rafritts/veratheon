package issue

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/grants"
	"github.com/rafritts/veratheon-tyrant/internal/limits"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/grantcheck"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/roster"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

var listOp = verb.Op{
	Name:    "list",
	Summary: "Issues, one line each, in progress first. for=me: assigned to you or a group you are in.",
	Args: []verb.Arg{
		{Name: "for", Type: verb.String, Summary: "me, @name, @group, human or none (unassigned)."},
		{Name: "status", Type: verb.String, Summary: "active (the default), closed, all, open, in_progress, blocked, done or dropped."},
		{Name: "label", Type: verb.String, Summary: "Only issues with this label.", Mend: verb.MendName('-', limits.LabelBytes)},
		{Name: "by", Type: verb.String, Summary: "Opened by me or @name."},
		{Name: "from", Type: verb.Integer, Summary: "Issues to skip."},
	},
	Build: func(args verb.Args) (verb.Work, error) {
		var q Query
		var err error
		for name, dst := range map[string]*string{"for": &q.For, "status": &q.Status, "label": &q.Label, "by": &q.By} {
			if *dst, err = args.String(name); err != nil {
				return verb.Work{}, err
			}
		}
		if q.From, err = args.Int("from", 0); err != nil {
			return verb.Work{}, err
		}
		if _, err := statuses(q.Status); err != nil {
			return verb.Work{}, err
		}
		if q.Label != "" {
			if q.Label, err = Label(q.Label); err != nil {
				return verb.Work{}, obs.E(obs.BadRequest, "argument label: lower-case letters, digits and -", nil)
			}
		}
		return verb.Work{Target: "issues", Run: func(ctx context.Context, tx *workspace.Tx) (answer.Answer, error) {
			return list(ctx, tx, q)
		}}, nil
	},
}

// Query is a list as a call or the human API writes it.
type Query struct {
	For, Status, Label, By string
	From                   int
}

// statuses reads status=.
func statuses(s string) ([]string, error) {
	switch st := strings.ReplaceAll(strings.ToLower(strings.TrimSpace(s)), " ", "_"); st {
	case "", "active":
		return []string{store.IssueOpen, store.IssueInProgress, store.IssueBlocked}, nil
	case "closed":
		return []string{store.IssueDone, store.IssueDropped}, nil
	case "all":
		return nil, nil
	case store.IssueOpen, store.IssueInProgress, store.IssueBlocked, store.IssueDone, store.IssueDropped:
		return []string{st}, nil
	}
	return nil, obs.E(obs.BadRequest, "argument status must be active, closed, all, open, in_progress, blocked, done or dropped", nil)
}

// Filter turns a query into the store's filter, resolving names. A
// refusal comes back for a name that is nobody.
func Filter(ctx context.Context, tx *workspace.Tx, people *roster.People, q Query, limit int) (store.IssueFilter, *answer.Refusal, error) {
	st, err := statuses(q.Status)
	if err != nil {
		return store.IssueFilter{}, answer.Refuse(err), nil
	}
	label := q.Label
	if label != "" {
		if label, err = Label(label); err != nil {
			return store.IssueFilter{}, answer.Refuse(err), nil
		}
	}
	f := store.IssueFilter{Statuses: st, Label: label, Skip: q.From, Limit: limit}
	switch strings.ToLower(strings.TrimSpace(q.For)) {
	case "":
	case "me":
		f.Principal, f.Groups = tx.Caller.ID, tx.Caller.Groups
	case "none", "nobody":
		f.Unassigned = true
	default:
		as, ref, err := ResolveAssignee(ctx, tx, people, q.For)
		if err != nil || ref != nil {
			return f, ref, err
		}
		if as.Kind == store.AssignGroup {
			f.Groups = []string{as.ID}
		} else {
			f.Principal = as.ID
		}
	}
	switch by := strings.TrimSpace(q.By); {
	case by == "":
	case strings.EqualFold(by, "me"):
		f.OpenedBy = tx.Caller.ID
	default:
		as, ref, err := ResolveAssignee(ctx, tx, people, by)
		if err != nil || ref != nil {
			return f, ref, err
		}
		if as.Kind != store.AssignPrincipal {
			return f, &answer.Refusal{Code: obs.BadRequest, Why: "by= names who opened an issue: me, human or @bot."}, nil
		}
		f.OpenedBy = as.ID
	}
	return f, nil, nil
}

func list(ctx context.Context, tx *workspace.Tx, q Query) (answer.Answer, error) {
	people, err := roster.Load(ctx, tx)
	if err != nil {
		return answer.Answer{}, err
	}
	if ref, err := grantcheck.Allow(ctx, tx, people, grants.Read, folder); err != nil || ref != nil {
		return answer.Answer{Refusal: ref}, err
	}
	f, ref, err := Filter(ctx, tx, people, q, limits.IssuesShown)
	if err != nil || ref != nil {
		return answer.Answer{Refusal: ref}, err
	}
	items, total, err := store.ListIssues(ctx, tx.Conn, f)
	if err != nil {
		return answer.Answer{}, err
	}
	counts, err := store.IssueCounts(ctx, tx.Conn, f)
	if err != nil {
		return answer.Answer{}, err
	}
	tx.Count(obs.Counts{RowsReturned: int64(len(items))})
	var b strings.Builder
	fmt.Fprintf(&b, "issues: %s (%d of %d)", heading(q), len(items), total)
	if c := countLine(counts); c != "" {
		b.WriteString(" · " + c)
	}
	for _, i := range items {
		b.WriteString("\n  " + Line(tx, people, i))
	}
	if len(items) == 0 {
		b.WriteString("\n  none")
	}
	rest := total - q.From - len(items)
	more := q
	more.From = q.From + len(items)
	if rest > 0 {
		fmt.Fprintf(&b, "\n  … %d more: %s", rest, more.call())
	}
	var next []answer.Call
	for _, i := range items {
		if len(next) == 2 {
			break
		}
		next = append(next, answer.C("issue", "read", "id", ID(i.ID)))
	}
	if rest > 0 {
		next = append(next, more.call())
	}
	if counts[store.IssueDropped] > 0 && f.Statuses != nil && !slices.Contains(f.Statuses, store.IssueDropped) {
		// The heading counts dropped issues the list leaves out.
		dropped := q
		dropped.Status, dropped.From = store.IssueDropped, 0
		next = append(next, dropped.call())
	}
	if len(items) == 0 && strings.EqualFold(q.For, "me") && tx.May(grants.Write, folder) {
		next = append(next, answer.C("issue", "list", "for", "none"))
	}
	if tx.May(grants.Write, folder) && tx.Caller.Kind != store.KindSupport {
		next = append(next, answer.C("issue", "open", "title", "…"))
	}
	return answer.Answer{Body: b.String(), Next: next}, nil
}

// Line is one issue in a list: number, status, title, assignee, labels,
// and who opened it when.
func Line(tx *workspace.Tx, people *roster.People, i store.Issue) string {
	s := fmt.Sprintf("%-11s %-11s %s", Ref(i.ID), Words(i.Status), quoteTitle(i.Title, 70))
	if i.AssigneeKind != "" {
		s += " · " + assigneeOf(tx, people, i).Label
	}
	if len(i.Labels) > 0 {
		s += " · " + strings.Join(i.Labels, ", ")
	}
	if store.IssueActive(i.Status) {
		s += " · opened by " + whoLabel(tx, people, i.OpenedBy) + " " + answer.Ago(tx.Now, i.OpenedAt)
	} else {
		s += " · closed by " + whoLabel(tx, people, i.ClosedBy) + " " + answer.Ago(tx.Now, i.ClosedAt)
	}
	return s
}

func heading(q Query) string {
	st := q.Status
	if st == "" {
		st = "active"
	}
	parts := []string{Words(st)}
	switch f := strings.ToLower(strings.TrimSpace(q.For)); f {
	case "":
	case "me":
		parts = append(parts, "assigned to you or your groups")
	case "none", "nobody":
		parts = append(parts, "unassigned")
	default:
		parts = append(parts, "assigned to "+q.For)
	}
	if q.Label != "" {
		parts = append(parts, "labelled "+q.Label)
	}
	if q.By != "" {
		parts = append(parts, "opened by "+q.By)
	}
	return strings.Join(parts, ", ")
}

// countLine is the counts by status of what the list picks.
func countLine(counts map[string]int) string {
	var parts []string
	for _, st := range []string{store.IssueInProgress, store.IssueOpen, store.IssueBlocked, store.IssueDone, store.IssueDropped} {
		if n := counts[st]; n > 0 {
			parts = append(parts, fmt.Sprintf("%s %d", Words(st), n))
		}
	}
	return strings.Join(parts, " · ")
}

func (q Query) call() answer.Call {
	c := answer.C("issue", "list")
	for _, kv := range [][2]string{{"for", q.For}, {"status", q.Status}, {"label", q.Label}, {"by", q.By}} {
		if kv[1] != "" {
			c.Args = append(c.Args, answer.Arg{Name: kv[0], Value: kv[1]})
		}
	}
	if q.From > 0 {
		c.Args = append(c.Args, answer.Arg{Name: "from", Value: fmt.Sprint(q.From)})
	}
	return c
}
