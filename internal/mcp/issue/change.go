package issue

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/grants"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

var changeOp = verb.Op{
	Name:          "change",
	NotForSupport: true,
	Summary:       "Change an issue's title, text, status (open, in_progress, blocked), assignee or labels. A status on a closed issue reopens it.",
	Args: []verb.Arg{
		{Name: "id", Type: verb.String, Required: true, Summary: "14 or #issues/14.", Example: "14"},
		{Name: "title", Type: verb.String, Summary: "A new title."},
		{Name: "body", Type: verb.String, Summary: "The whole new text; needs based_on.", Needs: "based_on"},
		{Name: "based_on", Type: verb.Integer, Summary: "The version you read, for body."},
		{Name: "status", Type: verb.String, Summary: "open, in_progress or blocked."},
		{Name: "note", Type: verb.String, Summary: "Why, on the timeline; required for blocked and to reopen."},
		{Name: "assign", Type: verb.String, Summary: "@bot, @group, human or none."},
		{Name: "labels", Type: verb.List, Summary: "The whole new set of labels; [] clears them.", Mend: mendLabels},
		{Name: "declare", Type: verb.String, Summary: "Why this must break a Rule on issues; recorded."},
	},
	Example: []string{"id", "14", "status", "in_progress"},
	Mutates: true,
	Build: func(args verb.Args) (verb.Work, error) {
		id, err := idArg(args)
		if err != nil {
			return verb.Work{}, err
		}
		c := Change{ID: id}
		if args.Has("title") {
			s, err := args.String("title")
			if err != nil {
				return verb.Work{}, err
			}
			t, err := titleArg(s)
			if err != nil {
				return verb.Work{}, err
			}
			c.Title = &t
		}
		if args.Has("body") {
			s, err := args.String("body")
			if err != nil {
				return verb.Work{}, err
			}
			b, err := bodyArg(s)
			if err != nil {
				return verb.Work{}, err
			}
			c.Body = &b
			// Left out, it is refused once the issue is read, with its
			// version in the fix.
			if c.BasedOn, err = args.Int("based_on", 0); err != nil {
				return verb.Work{}, err
			}
		}
		raw := map[string]string{}
		for _, name := range []string{"status", "note", "assign", "declare"} {
			if raw[name], err = args.String(name); err != nil {
				return verb.Work{}, err
			}
		}
		if raw["status"] != "" {
			if c.Status, err = activeStatus(raw["status"]); err != nil {
				return verb.Work{}, closeInstead(err, id, raw["status"], raw["note"])
			}
		}
		if c.Note, err = textArg("note", raw["note"], false); err != nil {
			return verb.Work{}, err
		}
		if c.Status == store.IssueBlocked && c.Note == "" {
			return verb.Work{}, obs.E(obs.BadRequest, "argument note is required with status=blocked: say what it waits for", nil)
		}
		c.Assign, c.Declare = strings.TrimSpace(raw["assign"]), strings.TrimSpace(raw["declare"])
		labels, mended, present, err := labelsArg(args)
		if err != nil {
			return verb.Work{}, err
		}
		if present {
			c.Labels, c.LabelsMended = &labels, mended
		}
		if c.Title == nil && c.Body == nil && c.Status == "" && c.Assign == "" && c.Labels == nil {
			return verb.Work{}, obs.E(obs.BadRequest, "argument title, body, status, assign or labels is required: say what to change", nil)
		}
		return verb.Work{Target: Path(id), Run: func(ctx context.Context, tx *workspace.Tx) (answer.Answer, error) {
			return ChangeIssue(ctx, tx, c)
		}}, nil
	},
}

// Change is a change to an issue; nil and "" fields are left as they are.
type Change struct {
	ID      int64
	Title   *string
	Body    *string
	BasedOn int
	Status  string
	Note    string
	Assign  string
	Labels  *[]string
	// LabelsMended says which labels were stored in another form than
	// sent, for the checked: line; "" for none.
	LabelsMended string
	Declare      string
}

// ChangeIssue makes a change as the caller.
func ChangeIssue(ctx context.Context, tx *workspace.Tx, c Change) (answer.Answer, error) {
	s, ref, err := load(ctx, tx, c.ID, grants.Write)
	if err != nil || ref != nil {
		return answer.Answer{Refusal: ref}, err
	}
	was, next := s.issue, s.issue
	id := ID(c.ID)
	if c.Body != nil && c.BasedOn <= 0 {
		// A bot sent body alone and was refused with no version to send:
		// the fix carries the issue's, to copy once the text was read there.
		fix := again(Change{ID: c.ID, Title: c.Title, Body: c.Body, BasedOn: was.Version})
		for _, a := range [][2]string{{"status", c.Status}, {"note", c.Note}, {"assign", c.Assign}} {
			if a[1] != "" {
				fix.Args = append(fix.Args, answer.Arg{Name: a[0], Value: a[1]})
			}
		}
		if c.Labels != nil {
			fix.Args = append(fix.Args, answer.Arg{Name: "labels", Value: strings.Join(*c.Labels, ",")})
		}
		return answer.Answer{Refusal: &answer.Refusal{Code: obs.BadRequest, Fix: &fix,
			Why: fmt.Sprintf("based_on is required with body: the version you read, so a change made since is not lost. %s's text is at version %d; if that is the version you read, send based_on=%d. Nothing was changed.", Ref(c.ID), was.Version, was.Version)},
			Next: []answer.Call{answer.C("issue", "read", "id", id)}}, nil
	}
	if c.Body != nil && c.BasedOn != was.Version && *c.Body != was.Body {
		fix := answer.C("issue", "read", "id", id)
		return answer.Answer{Refusal: &answer.Refusal{Code: obs.Conflict, Fix: &fix,
			Why: fmt.Sprintf("%s's text is at version %d, not %d: someone changed it since you read it. Nothing was changed; read it again and send your text with based_on=%d.", Ref(c.ID), was.Version, c.BasedOn, was.Version)}}, nil
	}
	var evs []store.IssueEvent
	add := func(kind, before, after, text string) {
		evs = append(evs, store.IssueEvent{IssueID: c.ID, At: tx.Now, Principal: tx.Caller.ID, Kind: kind,
			Before: before, After: after, Text: text, Why: tx.Why, RequestID: tx.RequestID})
	}
	var changed []string
	textChanged := false
	reopened := "" // the standing that let the caller reopen it
	if c.Title != nil && *c.Title != was.Title {
		next.Title, textChanged = *c.Title, true
		add(store.IssueTitle, was.Title, next.Title, "")
		changed = append(changed, "title "+quote(next.Title, 80))
	}
	if c.Body != nil && *c.Body != was.Body {
		next.Body, textChanged = *c.Body, true
		// The text it made is kept, so every version can be read back
		// (issue op=read version=) and two compared.
		add(store.IssueBody, "", next.Body, "")
		changed = append(changed, "text replaced")
	}
	if c.Status != "" && (c.Status != was.Status || (c.Note != "" && c.Note != was.StatusNote)) {
		reopen := !store.IssueActive(was.Status)
		if reopen {
			if c.Note == "" {
				return answer.Answer{Refusal: &answer.Refusal{Code: obs.BadRequest, Why: "Reopening an issue needs note=: say why it is not finished. Nothing was changed."}}, nil
			}
			standing, ref, err := s.mayClose(ctx)
			if err != nil || ref != nil {
				return answer.Answer{Refusal: ref}, err
			}
			reopened = standing
			next.ClosedAt, next.ClosedBy = time.Time{}, ""
			add(store.IssueReopened, was.Status, c.Status, c.Note)
			changed = append(changed, fmt.Sprintf("reopened as %s (was %s)", Words(c.Status), was.Status))
		} else {
			add(store.IssueStatus, was.Status, c.Status, c.Note)
			changed = append(changed, fmt.Sprintf("status %s (was %s)", Words(c.Status), Words(was.Status)))
		}
		next.Status, next.StatusNote = c.Status, c.Note
	}
	if c.Assign != "" {
		as, ref, err := ResolveAssignee(ctx, tx, s.people, c.Assign)
		if err != nil || ref != nil {
			return answer.Answer{Refusal: ref}, err
		}
		if as.Kind != was.AssigneeKind || as.ID != was.Assignee {
			before := ""
			if was.AssigneeKind != "" {
				before = was.AssigneeKind + ":" + was.Assignee
			}
			after := ""
			if as.Kind != "" {
				after = as.Kind + ":" + as.ID
			}
			next.AssigneeKind, next.Assignee = as.Kind, as.ID
			add(store.IssueAssignee, before, after, "")
			changed = append(changed, fmt.Sprintf("assigned %s (was %s)", as.Label, assigneeOf(tx, s.people, was).Label))
		}
	}
	if c.Labels != nil && !slices.Equal(*c.Labels, was.Labels) {
		next.Labels = *c.Labels
		add(store.IssueLabelsSet, strings.Join(was.Labels, ", "), strings.Join(next.Labels, ", "), "")
		changed = append(changed, "labels "+orNone(strings.Join(next.Labels, ", ")))
	}
	if len(evs) == 0 {
		tx.Unchanged()
		return answer.Answer{Body: fmt.Sprintf("%s already reads that way; nothing was changed.", Ref(c.ID)),
			Next: []answer.Call{answer.C("issue", "read", "id", id)}}, nil
	}
	var checks answer.Checks
	var v verdict
	if textChanged {
		text, err := mentionsOf(ctx, tx, was.OpenedBy, next.Title, next.Body)
		if err != nil {
			return answer.Answer{}, err
		}
		if v, err = checkRules(ctx, tx, c.ID, next.Title, next.Body, text.Found, c.Declare); err != nil {
			return answer.Answer{}, err
		}
		if v.stops() {
			return v.refusal(s.people, again(c))
		}
		next.Version, next.Mentions = was.Version+1, text.Mentions
		if err := keepRefs(ctx, tx, c.ID, text.Found); err != nil {
			return answer.Answer{}, err
		}
		checks.Add("Rules", v.finding(tx.DryRun))
		checks.Add("references", text.Finding)
	}
	next.ChangedBy, next.ChangedAt = tx.Caller.ID, tx.Now
	if err := store.SaveIssue(ctx, tx.Conn, next); err != nil {
		return answer.Answer{}, err
	}
	if c.Labels != nil {
		if err := store.SetIssueLabels(ctx, tx.Conn, c.ID, next.Labels); err != nil {
			return answer.Answer{}, err
		}
	}
	for _, e := range evs {
		e.Version = next.Version
		if _, err := store.AddIssueEvent(ctx, tx.Conn, e); err != nil {
			return answer.Answer{}, err
		}
	}
	if err := v.record(ctx, tx, "change", next); err != nil {
		return answer.Answer{}, err
	}
	checks.Add("Grants", "write on issues/")
	checks.Add("labels", c.LabelsMended)
	if reopened != "" {
		checks.Add("standing to reopen", reopened)
	}
	w, err := where(ctx, tx, s.people)
	if err != nil {
		return answer.Answer{}, err
	}
	undo := s.undoChange(was, next)
	st := &answer.Status{Did: fmt.Sprintf("issue change  %s  (%s, version %d)", Ref(c.ID), Words(next.Status), next.Version),
		Where: w, Changed: strings.Join(changed, " · "), Checked: checks, Undo: undo}
	if undo == nil {
		st.NoUndo = "change it back with issue op=change; the timeline keeps both"
	}
	s.issue = next
	return finish(tx, answer.Answer{Status: st, Next: s.next()}), nil
}

// undoChange is the call that puts back what one change made, when one
// call can: a status, an assignee, labels or a title.
func (s *session) undoChange(was, next store.Issue) *answer.Call {
	c := answer.C("issue", "change", "id", ID(was.ID))
	if next.Body != was.Body {
		return nil
	}
	if next.Title != was.Title {
		c.Args = append(c.Args, answer.Arg{Name: "title", Value: was.Title})
	}
	if next.Status != was.Status {
		if !store.IssueActive(was.Status) {
			u := answer.C("issue", "close", "id", ID(was.ID), "as", was.Status, "note", "…")
			return &u
		}
		c.Args = append(c.Args, answer.Arg{Name: "status", Value: was.Status})
		if was.Status == store.IssueBlocked {
			c.Args = append(c.Args, answer.Arg{Name: "note", Value: was.StatusNote})
		}
	}
	if next.AssigneeKind != was.AssigneeKind || next.Assignee != was.Assignee {
		label := assigneeOf(s.tx, s.people, was).Label
		switch {
		case was.AssigneeKind == "":
			label = "none"
		case label == "you":
			label = "@" + s.tx.Caller.Name
		case label == "the human":
			label = "human"
		}
		c.Args = append(c.Args, answer.Arg{Name: "assign", Value: label})
	}
	if !slices.Equal(next.Labels, was.Labels) {
		c.Args = append(c.Args, answer.Arg{Name: "labels", Value: strings.Join(was.Labels, ",")})
	}
	if len(c.Args) == 1 {
		return nil
	}
	return &c
}

// again is the change as a call, for the declare= fix of a Rule refusal.
func again(c Change) answer.Call {
	a := answer.C("issue", "change", "id", ID(c.ID))
	if c.Title != nil {
		a.Args = append(a.Args, answer.Arg{Name: "title", Value: *c.Title})
	}
	if c.Body != nil {
		a.Args = append(a.Args, answer.Arg{Name: "body", Value: "…"}, answer.Arg{Name: "based_on", Value: fmt.Sprint(c.BasedOn)})
	}
	return a
}
