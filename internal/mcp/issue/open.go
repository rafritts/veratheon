package issue

import (
	"context"
	"fmt"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/grants"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/grantcheck"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/queue"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/roster"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

var openOp = verb.Op{
	Name: "open",
	// Issues are the team's own work; support reads them, never files one.
	NotForSupport: true,
	// Bots name the bot to assign with assignee=.
	Aliases: map[string]string{"assignee": "assign"},
	Summary: "Open an issue. Refuses, writing nothing, one whose title may repeat an active issue's, unless duplicate_ok=true; warns of shared citations.",
	Args: []verb.Arg{
		{Name: "title", Type: verb.String, Summary: "One line, at most 300 bytes. Required unless from= is sent.", Example: "Q3 totals disagree with the ledger"},
		{Name: "from", Type: verb.String, Summary: "A queue item the issue is about, such as #queues/vetting/431: the issue says what it is and why it is stuck, and the item names the issue."},
		{Name: "body", Type: verb.String, Summary: "Markdown, at most 64 KB; #path and @name references are checked."},
		{Name: "assign", Type: verb.String, Summary: "@bot, @group, human or none (the default)."},
		{Name: "labels", Type: verb.List, Summary: "Up to 10 labels: lower-case letters, digits, -.", Mend: mendLabels},
		{Name: "duplicate_ok", Type: verb.Boolean, Summary: "Open although an active issue may repeat it."},
		{Name: "declare", Type: verb.String, Summary: "Why this must break a Rule on issues; recorded."},
	},
	Mutates: true,
	Example: []string{"title", "Q3 totals disagree with the ledger"},
	Build: func(args verb.Args) (verb.Work, error) {
		var in Opening
		var err error
		raw := map[string]string{}
		for _, name := range []string{"title", "body", "assign", "declare", "from"} {
			if raw[name], err = args.String(name); err != nil {
				return verb.Work{}, err
			}
		}
		if raw["from"] != "" {
			if in.From, err = queue.ParseID(raw["from"]); err != nil {
				return verb.Work{}, obs.E(obs.BadRequest, "argument from must be a queue item such as #queues/vetting/431", nil)
			}
		}
		if raw["title"] != "" || in.From == 0 {
			if in.Title, err = titleArg(raw["title"]); err != nil {
				return verb.Work{}, err
			}
		}
		if in.Body, err = bodyArg(raw["body"]); err != nil {
			return verb.Work{}, err
		}
		if in.Labels, in.LabelsMended, _, err = labelsArg(args); err != nil {
			return verb.Work{}, err
		}
		if in.DuplicateOK, err = args.Bool("duplicate_ok"); err != nil {
			return verb.Work{}, err
		}
		in.Assign, in.Declare = raw["assign"], strings.TrimSpace(raw["declare"])
		return verb.Work{Target: store.FolderIssue, Run: func(ctx context.Context, tx *workspace.Tx) (answer.Answer, error) {
			a, _, err := Open(ctx, tx, in)
			return a, err
		}}, nil
	},
}

// Opening is what a new issue is opened with.
type Opening struct {
	Title, Body string
	Assign      string // as written: @bot, @group, human, none or ""
	Labels      []string
	// LabelsMended says which labels were stored in another form than
	// sent, for the checked: line; "" for none.
	LabelsMended string
	DuplicateOK  bool
	Declare      string
	From         int64 // a queue item the issue is opened from; 0 for none
}

// Open opens an issue as the caller and returns its number (0 when the
// call was refused).
func Open(ctx context.Context, tx *workspace.Tx, in Opening) (answer.Answer, int64, error) {
	people, err := roster.Load(ctx, tx)
	if err != nil {
		return answer.Answer{}, 0, err
	}
	if ref, err := grantcheck.Allow(ctx, tx, people, grants.Write, folder); err != nil || ref != nil {
		return answer.Answer{Refusal: ref}, 0, err
	}
	var src queue.Source
	if in.From != 0 {
		var ref *answer.Refusal
		if src, ref, err = queue.ForIssue(ctx, tx, in.From); err != nil || ref != nil {
			return answer.Answer{Refusal: ref}, 0, err
		}
		if in.Title == "" {
			in.Title = src.Title
		}
		if in.Body == "" {
			in.Body = src.Body
		}
	}
	as := Assignee{Label: "nobody"}
	if in.Assign != "" {
		var ref *answer.Refusal
		if as, ref, err = ResolveAssignee(ctx, tx, people, in.Assign); err != nil || ref != nil {
			return answer.Answer{Refusal: ref}, 0, err
		}
	}
	text, err := mentionsOf(ctx, tx, tx.Caller.ID, in.Title, in.Body)
	if err != nil {
		return answer.Answer{}, 0, err
	}
	likely, citing, err := duplicates(ctx, tx, in.Title, text.Found)
	if err != nil {
		return answer.Answer{}, 0, err
	}
	// A title match is checked before anything is written: a bot warned
	// after the write spent a second call closing its own repeat. A shared
	// citation is only a warning, after it (dup.go).
	if len(likely) > 0 && !in.DuplicateOK {
		a, err := duplicateRefusal(in, likely, citing)
		return a, 0, err
	}
	last, err := store.LastIssueID(ctx, tx.Conn)
	if err != nil {
		return answer.Answer{}, 0, err
	}
	v, err := checkRules(ctx, tx, last+1, in.Title, in.Body, text.Found, in.Declare)
	if err != nil {
		return answer.Answer{}, 0, err
	}
	if v.stops() {
		again := answer.C("issue", "open", "title", in.Title)
		if in.Body != "" {
			again.Args = append(again.Args, answer.Arg{Name: "body", Value: "…"})
		}
		a, err := v.refusal(people, again)
		return a, 0, err
	}
	i := store.Issue{Title: in.Title, Body: in.Body, AssigneeKind: as.Kind, Assignee: as.ID, Mentions: text.Mentions,
		OpenedBy: tx.Caller.ID, OpenedAt: tx.Now, Labels: in.Labels, Version: 1, Status: store.IssueOpen}
	var kept []store.IssueLikely
	for _, l := range likely {
		kept = append(kept, store.IssueLikely{N: l.Issue.ID, Shared: l.Shared, All: l.All})
	}
	id, err := store.InsertIssue(ctx, tx.Conn, i, store.IssueEvent{At: tx.Now, Principal: tx.Caller.ID,
		Before: in.Title, After: in.Body, Mentions: text.Mentions, Why: tx.Why, RequestID: tx.RequestID, Likely: kept})
	if err != nil {
		return answer.Answer{}, 0, err
	}
	i.ID = id
	if as.Kind != "" {
		if _, err := store.AddIssueEvent(ctx, tx.Conn, store.IssueEvent{IssueID: id, At: tx.Now, Principal: tx.Caller.ID,
			Kind: store.IssueAssignee, After: as.Kind + ":" + as.ID, Version: 1, Why: tx.Why}); err != nil {
			return answer.Answer{}, 0, err
		}
	}
	if err := keepRefs(ctx, tx, id, text.Found); err != nil {
		return answer.Answer{}, 0, err
	}
	if in.From != 0 {
		if err := src.Opened(ctx, tx, id); err != nil {
			return answer.Answer{}, 0, err
		}
	}
	if err := v.record(ctx, tx, "open", i); err != nil {
		return answer.Answer{}, 0, err
	}
	w, err := where(ctx, tx, people)
	if err != nil {
		return answer.Answer{}, 0, err
	}
	changed := []string{"opened " + quote(in.Title, 80)}
	if as.Kind != "" {
		changed = append(changed, "assigned "+as.Label)
	}
	if len(in.Labels) > 0 {
		changed = append(changed, "labels "+strings.Join(in.Labels, ", "))
	}
	if in.From != 0 {
		changed = append(changed, "from "+src.Ref+", which now names this issue")
	}
	if m := named(people, text.Mentions); m != "" {
		changed = append(changed, "names "+m+": it is on their plate")
	}
	var checks answer.Checks
	checks.Add("likely duplicates", dupFinding(likely, citing))
	checks.Add("Rules", v.finding(tx.DryRun))
	checks.Add("references", text.Finding)
	checks.Add("title", bareInTitle(in.Title))
	checks.Add("labels", in.LabelsMended)
	undo := answer.C("issue", "close", "id", ID(id), "as", "dropped", "note", "…")
	st := &answer.Status{Did: fmt.Sprintf("issue open  %s  (open, version 1)", Ref(id)), Where: w,
		Changed: strings.Join(changed, " · "), Checked: checks, Undo: &undo}
	a := answer.Answer{Status: st, Next: []answer.Call{answer.C("issue", "read", "id", ID(id)), answer.C("issue", "list", "for", "me")}}
	if len(citing) > 0 {
		a.Body = citeWarning(id, citing)
		a.Next = append([]answer.Call{answer.C("issue", "read", "id", ID(citing[0].Issue.ID))}, a.Next...)
	}
	a, err = finish(tx, a).WithData(Opened{Number: id, Matches: matches(nil, citing)})
	return a, id, err
}

// named lists whom the mentions name, for changed: lines.
func named(people *roster.People, mentions string) string {
	var out []string
	for _, f := range strings.Fields(mentions) {
		switch {
		case strings.HasPrefix(f, "p:"):
			out = append(out, "@"+people.Name(strings.TrimPrefix(f, "p:")))
		case strings.HasPrefix(f, "g:"):
			out = append(out, "@"+strings.TrimPrefix(f, "g:"))
		}
	}
	return strings.Join(out, ", ")
}

// finish marks a dry run, as every change does.
func finish(tx *workspace.Tx, a answer.Answer) answer.Answer {
	if tx.DryRun && a.Status != nil {
		a.Status.Did += "  · dry run: not applied"
		a.Body = strings.TrimSpace("dry run: nothing was changed. Below is exactly what this call would do without dry_run=true.\n" + a.Body)
	}
	return a
}
