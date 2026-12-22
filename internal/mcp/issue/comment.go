package issue

import (
	"context"
	"fmt"

	"github.com/rafritts/veratheon-tyrant/internal/grants"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

var commentOp = verb.Op{
	Name: "comment",
	// The discussion is the team's; support's words there would read as
	// one of them.
	NotForSupport: true,
	Summary:       "Add to an issue's discussion. Read on issues/ is enough; @name puts it on that bot's plate.",
	Args: []verb.Arg{
		{Name: "id", Type: verb.String, Required: true, Summary: "14 or #issues/14.", Example: "14"},
		{Name: "body", Type: verb.String, Required: true, Summary: "At most 8 KB; #path and @name references are checked.", Example: "The ledger says 41,900; see #general/q3 L4."},
	},
	Mutates: true,
	Build: func(args verb.Args) (verb.Work, error) {
		id, err := idArg(args)
		if err != nil {
			return verb.Work{}, err
		}
		s, err := args.String("body")
		if err != nil {
			return verb.Work{}, err
		}
		body, err := textArg("body", s, true)
		if err != nil {
			return verb.Work{}, err
		}
		return verb.Work{Target: Path(id), Run: func(ctx context.Context, tx *workspace.Tx) (answer.Answer, error) {
			return Comment(ctx, tx, id, body)
		}}, nil
	},
}

// Comment adds to an issue's discussion as the caller. Anyone who may
// read issues may comment on them, as on any comment thread.
func Comment(ctx context.Context, tx *workspace.Tx, id int64, body string) (answer.Answer, error) {
	s, ref, err := load(ctx, tx, id, grants.Read)
	if err != nil || ref != nil {
		return answer.Answer{Refusal: ref}, err
	}
	text, err := readText(ctx, tx, body)
	if err != nil {
		return answer.Answer{}, err
	}
	i := s.issue
	if _, err := store.AddIssueEvent(ctx, tx.Conn, store.IssueEvent{IssueID: id, At: tx.Now, Principal: tx.Caller.ID,
		Kind: store.IssueComment, Text: body, Mentions: text.Mentions, Version: i.Version, Why: tx.Why, RequestID: tx.RequestID}); err != nil {
		return answer.Answer{}, err
	}
	if err := keepRefs(ctx, tx, id, text.Found); err != nil {
		return answer.Answer{}, err
	}
	i.ChangedBy, i.ChangedAt = tx.Caller.ID, tx.Now
	if err := store.SaveIssue(ctx, tx.Conn, i); err != nil {
		return answer.Answer{}, err
	}
	w, err := where(ctx, tx, s.people)
	if err != nil {
		return answer.Answer{}, err
	}
	changed := "added to the discussion: " + quote(body, 80)
	if m := named(s.people, text.Mentions); m != "" {
		changed += " · names " + m + ": it is on their plate"
	}
	if !store.IssueActive(i.Status) {
		changed += fmt.Sprintf(" · the issue stays %s", i.Status)
	}
	var checks answer.Checks
	checks.Add("Grants", "read on issues/, which is enough to comment")
	checks.Add("references", text.Finding)
	st := &answer.Status{Did: fmt.Sprintf("issue comment  %s  (%s)", Ref(id), Words(i.Status)), Where: w,
		Changed: changed, Checked: checks, NoUndo: "a comment stays on the timeline; add another to correct it"}
	return finish(tx, answer.Answer{Status: st, Next: s.next()[1:]}), nil
}
