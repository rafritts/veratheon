package issue

import (
	"context"
	"fmt"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/grants"
	"github.com/rafritts/veratheon-tyrant/internal/limits"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

var readOp = verb.Op{
	Name:    "read",
	Summary: "An issue: its text, what it references, and its timeline of changes and comments, latest page first.",
	Args: []verb.Arg{
		{Name: "id", Type: verb.String, Required: true, Summary: "14 or #issues/14.", Example: "14"},
		{Name: "from", Type: verb.Integer, Summary: "Timeline entries to skip, from the oldest."},
		{Name: "version", Type: verb.Integer, Summary: "Show the text as it was at this version."},
	},
	Build: func(args verb.Args) (verb.Work, error) {
		id, err := idArg(args)
		if err != nil {
			return verb.Work{}, err
		}
		from, err := args.Int("from", -1)
		if err != nil {
			return verb.Work{}, err
		}
		version, err := args.Int("version", 0)
		if err != nil {
			return verb.Work{}, err
		}
		return verb.Work{Target: Path(id), Run: func(ctx context.Context, tx *workspace.Tx) (answer.Answer, error) {
			return read(ctx, tx, id, from, version)
		}}, nil
	},
}

func read(ctx context.Context, tx *workspace.Tx, id int64, from, version int) (answer.Answer, error) {
	s, ref, err := load(ctx, tx, id, grants.Read)
	if err != nil || ref != nil {
		return answer.Answer{Refusal: ref}, err
	}
	i := s.issue
	title, body := i.Title, i.Body
	if version > 0 && version != i.Version {
		t, ok, err := store.IssueTextAt(ctx, tx.Conn, id, version)
		if err != nil {
			return answer.Answer{}, err
		}
		if !ok || version > i.Version {
			fix := answer.C("issue", "read", "id", ID(id))
			return answer.Answer{Refusal: &answer.Refusal{Code: obs.NotFound, Fix: &fix,
				Why: fmt.Sprintf("%s has versions 1 to %d.", Ref(id), i.Version)}}, nil
		}
		title, body = t.Title, t.Body
	}
	reads, err := store.IssueReads(ctx, tx.Conn, tx.Caller.ID)
	if err != nil {
		return answer.Answer{}, err
	}
	var b strings.Builder
	b.WriteString(s.header(i))
	if last, ok := reads[Path(id)]; ok {
		fmt.Fprintf(&b, "\nyou last read it %s", answer.Ago(tx.Now, last))
	}
	if r, err := resembled(ctx, tx, id); err != nil {
		return answer.Answer{}, err
	} else if r != "" {
		b.WriteString("\n" + r)
	}
	shown := fmt.Sprintf("version %d", i.Version)
	if version > 0 && version != i.Version {
		shown = fmt.Sprintf("version %d; the issue is now at version %d", version, i.Version)
	}
	fmt.Fprintf(&b, "\n\ntitle: %s\n──── text (%s) ────\n", title, shown)
	if body == "" {
		b.WriteString("(no text)")
	} else {
		b.WriteString(body)
	}
	b.WriteString("\n──── end of text ────")
	if r, err := s.references(ctx); err != nil {
		return answer.Answer{}, err
	} else if r != "" {
		b.WriteString("\n\n" + r)
	}
	tl, err := s.timeline(ctx, from)
	if err != nil {
		return answer.Answer{}, err
	}
	b.WriteString("\n\n" + tl)
	w, err := where(ctx, tx, s.people)
	if err != nil {
		return answer.Answer{}, err
	}
	return answer.Answer{Body: b.String(), Where: w, Next: s.next()}, nil
}

// resembled is the active issues the title resembled when it was opened,
// each with its status now; "" for none.
func resembled(ctx context.Context, tx *workspace.Tx, id int64) (string, error) {
	likely, err := store.IssueOpenedLikely(ctx, tx.Conn, id)
	if err != nil || len(likely) == 0 {
		return "", err
	}
	var out []string
	for _, l := range likely {
		status := "gone"
		if i, err := store.IssueByID(ctx, tx.Conn, l.N); err == nil {
			status = Words(i.Status)
		} else if obs.CodeOf(err) != obs.NotFound {
			return "", err
		}
		out = append(out, fmt.Sprintf("%s (%s)", Ref(l.N), status))
	}
	return "opened resembling " + strings.Join(out, ", "), nil
}

// header is the issue's first line and its facts.
func (s *session) header(i store.Issue) string {
	tx := s.tx
	h := fmt.Sprintf("── %s · %s · assigned %s", Ref(i.ID), Words(i.Status), assigneeOf(tx, s.people, i).Label)
	if len(i.Labels) > 0 {
		h += " · labels " + strings.Join(i.Labels, ", ")
	}
	h += fmt.Sprintf(" · version %d ──", i.Version)
	h += fmt.Sprintf("\nopened by %s %s", whoLabel(tx, s.people, i.OpenedBy), answer.Ago(tx.Now, i.OpenedAt))
	if !i.ChangedAt.Equal(i.OpenedAt) {
		h += fmt.Sprintf(" · last changed by %s %s", whoLabel(tx, s.people, i.ChangedBy), answer.Ago(tx.Now, i.ChangedAt))
	}
	switch {
	case !store.IssueActive(i.Status):
		h += fmt.Sprintf("\nclosed as %s by %s %s", i.Status, whoLabel(tx, s.people, i.ClosedBy), answer.Ago(tx.Now, i.ClosedAt))
		if i.StatusNote != "" {
			h += ": " + quote(i.StatusNote, 120)
		}
	case i.StatusNote != "":
		h += fmt.Sprintf("\n%s: %s", Words(i.Status), quote(i.StatusNote, 120))
	}
	return h
}

// timeline is one page of the issue's timeline: the latest page unless
// from says otherwise.
func (s *session) timeline(ctx context.Context, from int) (string, error) {
	tx := s.tx
	_, total, err := store.IssueEvents(ctx, tx.Conn, s.issue.ID, 0, 0)
	if err != nil {
		return "", err
	}
	if from < 0 {
		from = max(0, total-limits.IssueEvents)
	}
	evs, _, err := store.IssueEvents(ctx, tx.Conn, s.issue.ID, from, limits.IssueEvents)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	if len(evs) == 0 {
		fmt.Fprintf(&b, "timeline: %d entries", total)
		return b.String(), nil
	}
	fmt.Fprintf(&b, "timeline (%d-%d of %d):", from+1, from+len(evs), total)
	if from > 0 {
		fmt.Fprintf(&b, "\n  … %d earlier: issue read id=%d from=%d", from, s.issue.ID, max(0, from-limits.IssueEvents))
	}
	for _, e := range evs {
		b.WriteString("\n" + s.event(e))
	}
	return b.String(), nil
}

// event is one timeline entry. A comment is shown whole; a change says
// what it made.
func (s *session) event(e store.IssueEvent) string {
	who := whoLabel(s.tx, s.people, e.Principal)
	when := answer.Ago(s.tx.Now, e.At)
	var what string
	switch e.Kind {
	case store.IssueOpened:
		what = "opened it"
	case store.IssueComment:
		return fmt.Sprintf("  %s, %s:\n%s", who, when, indent(e.Text))
	case store.IssueTitle:
		what = fmt.Sprintf("retitled it %s (version %d)", quote(e.After, 80), e.Version)
	case store.IssueBody:
		what = fmt.Sprintf("changed the text (version %d): issue read id=%d version=%d", e.Version, e.IssueID, e.Version)
	case store.IssueStatus:
		what = "set it " + Words(e.After)
	case store.IssueAssignee:
		what = "assigned it to " + s.assigneeWords(e.After)
		if e.After == "" {
			what = "took it off " + s.assigneeWords(e.Before)
		}
	case store.IssueLabelsSet:
		what = "set labels: " + orNone(e.After)
	case store.IssueClosed:
		what = "closed it as " + e.After
	case store.IssueReopened:
		what = "reopened it as " + Words(e.After)
	}
	line := fmt.Sprintf("  %s, %s: %s", who, when, what)
	if e.Text != "" {
		line += ": " + quote(e.Text, 160)
	}
	if e.Why != "" && e.Kind != store.IssueComment {
		line += " · why: " + quote(e.Why, 80)
	}
	return line
}

// assigneeWords reads an assignee as an event stores it, "kind:id".
func (s *session) assigneeWords(v string) string {
	kind, id, _ := strings.Cut(v, ":")
	return assigneeOf(s.tx, s.people, store.Issue{AssigneeKind: kind, Assignee: id}).Label
}

func orNone(s string) string {
	if s == "" {
		return "none"
	}
	return s
}

func indent(s string) string {
	return "    " + strings.ReplaceAll(strings.TrimRight(s, "\n"), "\n", "\n    ")
}

// next is what makes sense from an issue: comment on it, take it on,
// close it, or reopen it.
func (s *session) next() []answer.Call {
	tx, i, id := s.tx, s.issue, ID(s.issue.ID)
	if tx.Caller.Kind == store.KindSupport {
		return nil
	}
	next := []answer.Call{answer.C("issue", "comment", "id", id, "body", "…")}
	write := tx.May(grants.Write, folder)
	switch {
	case !store.IssueActive(i.Status):
		if CanClose(tx, i) {
			next = append(next, answer.C("issue", "change", "id", id, "status", "open", "note", "…"))
		}
		return next
	case write && i.Status == store.IssueOpen && holds(tx.Caller, i):
		next = append(next, answer.C("issue", "change", "id", id, "status", "in_progress"))
	case write && i.AssigneeKind == "":
		next = append(next, answer.C("issue", "change", "id", id, "assign", "@"+tx.Caller.Name, "status", "in_progress"))
	}
	if CanClose(tx, i) {
		next = append(next, answer.C("issue", "close", "id", id, "note", "…"))
	}
	return next
}
