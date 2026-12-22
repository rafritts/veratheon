package issue

import (
	"context"
	"fmt"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/grants"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/refs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

var closeOp = verb.Op{
	Name:          "close",
	NotForSupport: true,
	Summary:       "Close an issue as done (the default), dropped, or duplicate of another (as=duplicate of=…, kept as dropped). The opener, the assignee, manage on issues/, the librarian, the Chief of Staff and the human may.",
	Args: []verb.Arg{
		{Name: "id", Type: verb.String, Required: true, Summary: "14 or #issues/14.", Example: "14"},
		{Name: "note", Type: verb.String, Required: true, Summary: "What was done, or why it is dropped; at most 8 KB.", Example: "Fixed: the totals match the ledger."},
		{Name: "as", Type: verb.String, Summary: "done, dropped or duplicate."},
		{Name: "of", Type: verb.String, Summary: "With as=duplicate: the issue this one repeats, 14 or #issues/14.", Example: "9"},
	},
	Mutates: true,
	Build: func(args verb.Args) (verb.Work, error) {
		id, err := idArg(args)
		if err != nil {
			return verb.Work{}, err
		}
		s, err := args.String("note")
		if err != nil {
			return verb.Work{}, err
		}
		text, err := textArg("note", s, true)
		if err != nil {
			return verb.Work{}, err
		}
		as, err := args.String("as")
		if err != nil {
			return verb.Work{}, err
		}
		status, of, err := closeOutcome(args, id, as)
		if err != nil {
			return verb.Work{}, err
		}
		return verb.Work{Target: Path(id), Run: func(ctx context.Context, tx *workspace.Tx) (answer.Answer, error) {
			return Close(ctx, tx, id, status, text, of)
		}}, nil
	},
}

// closeOutcome reads as= and of=: the status to close with and, for
// as=duplicate, the issue repeated (0 otherwise). A duplicate is kept as
// dropped, its note naming the other issue, so nothing else changes shape.
func closeOutcome(args verb.Args, id int64, as string) (string, int64, error) {
	if !strings.EqualFold(strings.TrimSpace(as), duplicate) {
		if _, sent := args["of"]; sent {
			return "", 0, obs.E(obs.BadRequest, "argument of goes with as=duplicate: issue op=close id=… as=duplicate of=9 note=…", nil)
		}
		status, err := closedStatus(as)
		return status, 0, err
	}
	if _, sent := args["of"]; !sent {
		return "", 0, obs.E(obs.BadRequest, "argument of is required with as=duplicate: the issue this one repeats, such as of=9", nil)
	}
	of, err := issueArg(args, "of")
	if err != nil {
		return "", 0, err
	}
	if of == id {
		return "", 0, obs.E(obs.BadRequest, "argument of names the issue being closed: an issue cannot repeat itself", nil)
	}
	return store.IssueDropped, of, nil
}

// duplicate is as= for an issue that repeats another.
const duplicate = "duplicate"

// duplicateNote is the note of an issue closed as a repeat of issue of:
// "duplicate of #issues/9", then the caller's words unless they already
// name it.
func duplicateNote(of int64, text string) string {
	lead := "duplicate of " + Ref(of)
	if strings.TrimSpace(text) == "" {
		return lead
	}
	for _, r := range refs.Parse(text) {
		if r.Name == Path(of) {
			return text
		}
	}
	return lead + ": " + text
}

// Close closes an issue as the caller, with a note on the timeline. The
// human API passes an empty note when the human closes one without words.
// of is the issue this one repeats, for a close as duplicate; 0 otherwise.
func Close(ctx context.Context, tx *workspace.Tx, id int64, status, text string, of int64) (answer.Answer, error) {
	s, ref, err := load(ctx, tx, id, grants.Read)
	if err != nil || ref != nil {
		return answer.Answer{Refusal: ref}, err
	}
	if of != 0 {
		// The issue repeated must exist: a pointer to nothing helps no one.
		if _, ref, err := load(ctx, tx, of, grants.Read); err != nil || ref != nil {
			return answer.Answer{Refusal: ref}, err
		}
		text = duplicateNote(of, text)
	}
	was := s.issue
	if !store.IssueActive(was.Status) {
		tx.Unchanged()
		body := fmt.Sprintf("%s is already closed: %s by %s %s; nothing was changed.", Ref(id), was.Status, whoLabel(tx, s.people, was.ClosedBy), answer.Ago(tx.Now, was.ClosedAt))
		var next []answer.Call
		if CanClose(tx, was) {
			next = append(next, answer.C("issue", "change", "id", ID(id), "status", "open", "note", "…"))
		}
		return answer.Answer{Body: body, Next: next}, nil
	}
	standing, ref, err := s.mayClose(ctx)
	if err != nil || ref != nil {
		return answer.Answer{Refusal: ref}, err
	}
	text2, err := readText(ctx, tx, text)
	if err != nil {
		return answer.Answer{}, err
	}
	next := was
	next.Status, next.StatusNote, next.ClosedBy, next.ClosedAt = status, text, tx.Caller.ID, tx.Now
	next.ChangedBy, next.ChangedAt = tx.Caller.ID, tx.Now
	if err := store.SaveIssue(ctx, tx.Conn, next); err != nil {
		return answer.Answer{}, err
	}
	if _, err := store.AddIssueEvent(ctx, tx.Conn, store.IssueEvent{IssueID: id, At: tx.Now, Principal: tx.Caller.ID, Kind: store.IssueClosed,
		Before: was.Status, After: status, Text: text, Mentions: text2.Mentions, Version: was.Version, Why: tx.Why, RequestID: tx.RequestID}); err != nil {
		return answer.Answer{}, err
	}
	if err := keepRefs(ctx, tx, id, text2.Found); err != nil {
		return answer.Answer{}, err
	}
	w, err := where(ctx, tx, s.people)
	if err != nil {
		return answer.Answer{}, err
	}
	changed := fmt.Sprintf("%s closed as %s (was %s)", Ref(id), status, Words(was.Status))
	if text != "" {
		changed += ": " + quote(text, 80)
	}
	if was.OpenedBy != tx.Caller.ID {
		changed += " · " + whoLabel(tx, s.people, was.OpenedBy) + " sees it on their plate"
	}
	var checks answer.Checks
	checks.Add("standing", standing)
	if text != "" {
		checks.Add("references", text2.Finding)
	}
	undo := answer.C("issue", "change", "id", ID(id), "status", was.Status, "note", "…")
	did := fmt.Sprintf("issue close  %s  (%s)", Ref(id), status)
	if of != 0 {
		did = fmt.Sprintf("issue close  %s  (%s, duplicate of %s)", Ref(id), status, Ref(of))
	}
	st := &answer.Status{Did: did, Where: w, Changed: changed, Checked: checks, Undo: &undo}
	return finish(tx, answer.Answer{Status: st, Next: []answer.Call{answer.C("issue", "list", "for", "me")}}), nil
}
