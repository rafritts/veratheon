package comment

import (
	"context"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/grants"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/roster"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/refs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// readLevel is what seeing a thread needs on its anchor, and what adding to
// one needs: anyone who can see a thing can comment on it.
const readLevel = grants.Read

// assignee is who a thread is handed to.
type assignee struct {
	kind  string // "" (nobody), principal or group
	id    string // principal id or group name
	label string // "@sales-bot"
}

// resolveAssignee reads "@sales-bot", "sales-bot", "@cs-reps" or "none".
// Only a bot or a group can be handed a thread; the human reads the board.
func resolveAssignee(ctx context.Context, tx *workspace.Tx, people *roster.People, s string) (assignee, *answer.Refusal, error) {
	s = strings.TrimPrefix(strings.TrimSpace(s), "@")
	if strings.EqualFold(s, "none") {
		return assignee{label: "nobody"}, nil, nil
	}
	r, ok := refs.ParseOne("@" + s)
	if !ok {
		fix := answer.C("look", "")
		return assignee{}, &answer.Refusal{Code: obs.BadRequest, Why: "A thread is assigned to a bot or a group, written as @name, or to none.", Fix: &fix}, nil
	}
	t, err := (&refs.Resolver{Conn: tx.Conn}).Resolve(ctx, r)
	if err != nil {
		return assignee{}, nil, err
	}
	switch {
	case t.What == refs.Group:
		return assignee{kind: "group", id: t.Group.Name, label: "@" + t.Group.Name}, nil, nil
	case t.What == refs.Principal && t.Principal.Kind.Agent() && !t.Principal.Evicted:
		return assignee{kind: "principal", id: t.Principal.ID, label: "@" + t.Principal.Name}, nil, nil
	case t.What == refs.Principal:
		return assignee{}, &answer.Refusal{Code: obs.BadRequest,
			Why: "@" + t.Principal.Name + " cannot be handed a thread: only a bot on the team, a guest or a group can be. The human reads the board."}, nil
	}
	r2 := &answer.Refusal{Code: obs.NotFound, Why: "No bot or group is named @" + s + ".", Closest: t.Nearest}
	return assignee{}, r2, nil
}

// assigneeLabel names a thread's assignee for a reader, "" when none.
func assigneeLabel(people *roster.People, t store.Thread) string {
	switch t.AssigneeKind {
	case "principal":
		return "@" + people.Name(t.Assignee)
	case "group":
		return "@" + t.Assignee
	}
	return ""
}

// assignedTo reports whether a thread is handed to the principal or one of
// its groups.
func assignedTo(t store.Thread, principalID string, groups []string) bool {
	switch t.AssigneeKind {
	case "principal":
		return t.Assignee == principalID
	case "group":
		for _, g := range groups {
			if g == t.Assignee {
				return true
			}
		}
	}
	return false
}
