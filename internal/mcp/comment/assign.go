package comment

import (
	"context"
	"fmt"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

var assignOp = verb.Op{
	Name: "assign",
	// Comments are the human and their bots talking; support is
	// neither, and its words there would read as one of them.
	NotForSupport: true,
	Summary:       "Hand a thread to a bot or group: it waits in their for=me and briefing.",
	Args: []verb.Arg{
		{Name: "id", Type: verb.String, Required: true, Summary: "c41."},
		{Name: "to", Type: verb.String, Required: true, Summary: "@bot, @group or none."},
	},
	Mutates: true,
	Rank:    "librarian",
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

// mayAssign reports whether the caller hands threads out: the librarian and
// above, as the desk is resolved.
func mayAssign(tx *workspace.Tx) bool {
	switch tx.Caller.Rank {
	case store.RankLibrarian, store.RankChiefOfStaff, store.RankHuman:
		return true
	}
	return false
}

// Assign hands a thread to a bot or a group, or to nobody with "none". The
// caller has already been allowed to (librarian and above, or the human).
func Assign(ctx context.Context, tx *workspace.Tx, id int64, to string) (answer.Answer, error) {
	s, ref, err := open(ctx, tx, id)
	if err != nil || ref != nil {
		return answer.Answer{Refusal: ref}, err
	}
	who, ref, err := resolveAssignee(ctx, tx, s.people, to)
	if err != nil || ref != nil {
		return answer.Answer{Refusal: ref}, err
	}
	before := assigneeLabel(s.people, s.th.row)
	if err := store.AssignThread(ctx, tx.Conn, s.th.row.ID, who.kind, who.id, tx.Now); err != nil {
		return answer.Answer{}, err
	}
	if tx.Caller.Rank == store.RankChiefOfStaff {
		tx.MarkOverride()
	}
	var checks answer.Checks
	switch {
	case who.kind == "":
		checks.Add("assignee", "none: the thread waits only for those it names with @")
	case who.kind == "group":
		checks.Add("assignee", "group "+who.id+": it waits for every member")
	default:
		checks.Add("assignee", "a bot: it leads that bot's comment op=list for=me and its briefing")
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
	a := answer.Answer{Status: st, Body: "Veratheon does not tell " + who.label + ": it sees the thread the next time it lists its comments or reads its briefing.",
		Next: []answer.Call{answer.C("comment", "list")}}
	if who.kind == "" {
		a.Body = ""
	}
	return finish(tx, a), nil
}
