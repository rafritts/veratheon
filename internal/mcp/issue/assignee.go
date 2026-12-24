package issue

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

// Assignee is who an issue is handed to: @tyrant, the human, or nobody (ID "").
type Assignee struct {
	ID    string // principal id, "" for nobody
	Label string // "@tyrant", "the human", "nobody"
}

// ResolveAssignee reads "@tyrant", "@human", "human", "me", or "none"/"".
func ResolveAssignee(ctx context.Context, tx *workspace.Tx, people *roster.People, s string) (Assignee, *answer.Refusal, error) {
	s = strings.TrimSpace(s)
	switch strings.ToLower(strings.TrimPrefix(s, "@")) {
	case "", "none", "nobody":
		return Assignee{Label: "nobody"}, nil, nil
	case "me":
		label := "@" + tx.Caller.Name
		if tx.Caller.Kind == store.KindHuman {
			label = "the human"
		}
		return Assignee{ID: tx.Caller.ID, Label: label}, nil, nil
	case "human", "the human":
		for _, p := range people.All() {
			if p.Kind == store.KindHuman {
				return Assignee{ID: p.ID, Label: "the human"}, nil, nil
			}
		}
		return Assignee{}, &answer.Refusal{Code: obs.NotFound, Why: "The human is not recorded in this workspace."}, nil
	}
	r, ok := refs.ParseOne("@" + strings.TrimPrefix(s, "@"))
	if !ok {
		return Assignee{}, &answer.Refusal{Code: obs.BadRequest, Why: "An issue is assigned to @tyrant, @human, me, or none."}, nil
	}
	t, err := (&refs.Resolver{Conn: tx.Conn}).Resolve(ctx, r)
	if err != nil {
		return Assignee{}, nil, err
	}
	if t.What == refs.Principal {
		label := "@" + t.Principal.Name
		if t.Principal.Kind == store.KindHuman {
			label = "the human"
		}
		return Assignee{ID: t.Principal.ID, Label: label}, nil, nil
	}
	return Assignee{}, &answer.Refusal{Code: obs.NotFound, Why: "No one is named " + r.String() + ".", Closest: t.Nearest}, nil
}

// assigneeOf is the assignee an issue holds.
func assigneeOf(tx *workspace.Tx, people *roster.People, i store.Issue) Assignee {
	if i.Assignee == "" {
		return Assignee{Label: "nobody"}
	}
	return Assignee{ID: i.Assignee, Label: whoLabel(tx, people, i.Assignee)}
}

// whoLabel names a principal for a reader: "you", "the human", "@tyrant".
func whoLabel(tx *workspace.Tx, people *roster.People, id string) string {
	if id == tx.Caller.ID {
		return "you"
	}
	for _, p := range people.All() {
		if p.ID == id {
			if p.Kind == store.KindHuman {
				return "the human"
			}
			return "@" + p.Name
		}
	}
	return people.Who(tx, id)
}

// holds reports whether the issue is assigned to the caller.
func holds(c workspace.Caller, i store.Issue) bool {
	return i.Assignee != "" && i.Assignee == c.ID
}
