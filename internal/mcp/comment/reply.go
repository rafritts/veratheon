package comment

import (
	"context"
	"fmt"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

var replyOp = verb.Op{
	Name: "reply",
	// Comments are the human and their bots talking; support is
	// neither, and its words there would read as one of them.
	NotForSupport: true,
	Summary:       "Reply in a thread. To close it saying what you did, use done instead.",
	Args: []verb.Arg{
		{Name: "id", Type: verb.String, Required: true, Summary: "c41."},
		{Name: "body", Type: verb.String, Required: true, Summary: "Text, with @ and # references; at most 8 KB."},
	},
	Mutates: true,
	Build: func(args verb.Args) (verb.Work, error) {
		id, err := idArg(args)
		if err != nil {
			return verb.Work{}, err
		}
		text, err := args.String("body")
		if err != nil {
			return verb.Work{}, err
		}
		if text, err = bodyArg(text, true); err != nil {
			return verb.Work{}, err
		}
		return verb.Work{Target: Ref(id), Run: func(ctx context.Context, tx *workspace.Tx) (answer.Answer, error) {
			return Reply(ctx, tx, id, text)
		}}, nil
	},
}

// Reply adds a comment to a thread as the caller.
func Reply(ctx context.Context, tx *workspace.Tx, id int64, text string) (answer.Answer, error) {
	s, ref, err := open(ctx, tx, id)
	if err != nil || ref != nil {
		return answer.Answer{Refusal: ref}, err
	}
	cid, finding, err := s.post(ctx, text, store.CommentSaid)
	if err != nil {
		return answer.Answer{}, err
	}
	var checks answer.Checks
	checks.Add("references", finding)
	changed := fmt.Sprintf("%s added to %s: %q", Ref(cid), s.ref(), answer.Clip(firstLine(text), 80))
	if s.th.row.State == store.ThreadDone {
		changed += " · the thread stays done; comment op=reopen opens it again"
	}
	st, err := s.status(ctx, fmt.Sprintf("comment reply  %s  (%s, in %s)", Ref(cid), KindOf(tx.Caller), s.ref()), changed, checks)
	if err != nil {
		return answer.Answer{}, err
	}
	st.NoUndo = "a comment stays in the thread"
	a := answer.Answer{Status: st}
	if s.th.row.State == store.ThreadOpen {
		a.Next = append(a.Next, answer.C("comment", "done", "id", s.ref(), "note", "…"))
	}
	a.Next = append(a.Next, answer.C("comment", "list", "for", "me"))
	return finish(tx, a), nil
}
