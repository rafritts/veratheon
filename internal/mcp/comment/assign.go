package comment

import (
	"context"
	"fmt"

	"github.com/rafritts/veratheon/internal/mcp/answer"
	"github.com/rafritts/veratheon/internal/mcp/verb"
	"github.com/rafritts/veratheon/internal/store"
	"github.com/rafritts/veratheon/internal/workspace"
)

var assignOp = verb.Op{
	Name:    "assign",
	Summary: "Hand a thread to @tyrant or @human, or clear it with none: it waits in their for=me and briefing.",
	Args: []verb.Arg{
		{Name: "id", Type: verb.String, Required: true, Summary: "c41."},
		{Name: "to", Type: verb.String, Required: true, Summary: "@tyrant, @human or none."},
	},
	Mutates: true,
	Build: func(args verb.Args) (verb.Work, error) {
		id, err := idArg(args)
		if err != nil {
			return verb.Work{}, err
		}
		to, err := args.Need("to")
		if err != nil {
			return verb.Work{}, err
		}
		return verb.Work{Target: Ref(id), Run: func(ctx context.Context, tx *workspace.Tx) (answer.Answer, error) {
			return Assign(ctx, tx, id, to)
		}}, nil
	},
}

// Assign hands a thread to a principal, or to nobody with "none".
func Assign(ctx context.Context, tx *workspace.Tx, id int64, to string) (answer.Answer, error) {
	s, ref, err := open(ctx, tx, id)
	if err != nil || ref != nil {
		return answer.Answer{Refusal: ref}, err
	}
	who, ref, err := resolveAssignee(ctx, tx, to)
	if err != nil || ref != nil {
		return answer.Answer{Refusal: ref}, err
	}
	before := assigneeLabel(s.people, s.th.row)
	if err := store.AssignThread(ctx, tx.Conn, s.th.row.ID, who.id, tx.Now); err != nil {
		return answer.Answer{}, err
	}
	var checks answer.Checks
	if who.id == "" {
		checks.Add("assignee", "none: the thread waits only for those it names with @")
	} else {
		checks.Add("assignee", who.label+": it leads their comment op=list for=me and briefing")
	}
	changed := fmt.Sprintf("%s assigned to %s", s.ref(), who.label)
	if before != "" {
		changed += " (was " + before + ")"
	}
	st, err := s.status(ctx, fmt.Sprintf("comment assign  %s  (%s)", s.ref(), who.label), changed, checks)
	if err != nil {
		return answer.Answer{}, err
	}
	back := "none"
	if before != "" {
		back = before
	}
	undo := answer.C("comment", "assign", "id", s.ref(), "to", back)
	st.Undo = &undo
	a := answer.Answer{Status: st, Body: "Veratheon does not tell " + who.label + ": they see the thread the next time they list comments or read their briefing.",
		Next: []answer.Call{answer.C("comment", "list")}}
	if who.id == "" {
		a.Body = ""
	}
	return finish(tx, a), nil
}
