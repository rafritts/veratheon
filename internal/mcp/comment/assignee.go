package comment

import (
	"context"
	"strings"

	"github.com/rafritts/veratheon/internal/mcp/answer"
	"github.com/rafritts/veratheon/internal/mcp/roster"
	"github.com/rafritts/veratheon/internal/obs"
	"github.com/rafritts/veratheon/internal/refs"
	"github.com/rafritts/veratheon/internal/store"
	"github.com/rafritts/veratheon/internal/workspace"
)

// assignee is who a thread is handed to.
type assignee struct {
	id    string // principal id, "" for nobody
	label string // "@tyrant", "@human", or "nobody"
}

// resolveAssignee reads "@tyrant", "tyrant", "@human", or "none".
func resolveAssignee(ctx context.Context, tx *workspace.Tx, s string) (assignee, *answer.Refusal, error) {
	s = strings.TrimPrefix(strings.TrimSpace(s), "@")
	if strings.EqualFold(s, "none") {
		return assignee{label: "nobody"}, nil, nil
	}
	r, ok := refs.ParseOne("@" + s)
	if !ok {
		fix := answer.C("look", "")
		return assignee{}, &answer.Refusal{Code: obs.BadRequest, Why: "A thread is assigned to @tyrant, @human, or none.", Fix: &fix}, nil
	}
	t, err := (&refs.Resolver{Conn: tx.Conn}).Resolve(ctx, r)
	if err != nil {
		return assignee{}, nil, err
	}
	if t.What == refs.Principal {
		return assignee{id: t.Principal.ID, label: "@" + t.Principal.Name}, nil, nil
	}
	r2 := &answer.Refusal{Code: obs.NotFound, Why: "No one is named @" + s + ".", Closest: t.Nearest}
	return assignee{}, r2, nil
}

// assigneeLabel names a thread's assignee for a reader, "" when none.
func assigneeLabel(people *roster.People, t store.Thread) string {
	if t.Assignee == "" {
		return ""
	}
	return "@" + people.Name(t.Assignee)
}

// assignedTo reports whether a thread is handed to the principal.
func assignedTo(t store.Thread, principalID string) bool {
	return t.Assignee != "" && t.Assignee == principalID
}
