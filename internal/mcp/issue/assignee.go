package issue

import (
	"context"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/roster"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/refs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// Assignee is who an issue is handed to: a bot, the human, a group, or
// nobody (Kind "").
type Assignee struct {
	Kind  string // "", principal or group
	ID    string // principal id or group name
	Label string // "@fin-bot", "the human", "@finance", "nobody"
}

// ResolveAssignee reads "@fin-bot", "@finance", "human" or "none".
func ResolveAssignee(ctx context.Context, tx *workspace.Tx, people *roster.People, s string) (Assignee, *answer.Refusal, error) {
	s = strings.TrimSpace(s)
	switch strings.ToLower(strings.TrimPrefix(s, "@")) {
	case "none", "nobody":
		return Assignee{Label: "nobody"}, nil, nil
	case "human", "the human":
		for _, p := range people.All() {
			if p.Kind == store.KindHuman && !p.Evicted {
				return Assignee{Kind: store.AssignPrincipal, ID: p.ID, Label: "the human"}, nil, nil
			}
		}
		return Assignee{}, &answer.Refusal{Code: obs.NotFound, Why: "The human has not used this workspace yet, so an issue cannot be handed to them."}, nil
	}
	r, ok := refs.ParseOne("@" + strings.TrimPrefix(s, "@"))
	if !ok {
		return Assignee{}, &answer.Refusal{Code: obs.BadRequest, Why: "An issue is assigned to a bot or a group written as @name, to human, or to none."}, nil
	}
	t, err := (&refs.Resolver{Conn: tx.Conn}).Resolve(ctx, r)
	if err != nil {
		return Assignee{}, nil, err
	}
	switch {
	case t.What == refs.Group:
		return Assignee{Kind: store.AssignGroup, ID: t.Group.Name, Label: "@" + t.Group.Name}, nil, nil
	case t.What == refs.Principal && t.Principal.Kind == store.KindHuman && !t.Principal.Evicted:
		return Assignee{Kind: store.AssignPrincipal, ID: t.Principal.ID, Label: "the human"}, nil, nil
	case t.What == refs.Principal && t.Principal.Kind.Agent() && !t.Principal.Evicted:
		return Assignee{Kind: store.AssignPrincipal, ID: t.Principal.ID, Label: "@" + t.Principal.Name}, nil, nil
	case t.What == refs.Principal:
		return Assignee{}, &answer.Refusal{Code: obs.BadRequest, Why: "@" + t.Principal.Name + " cannot be handed an issue: only a bot on the team, the human or a group can be."}, nil
	}
	return Assignee{}, &answer.Refusal{Code: obs.NotFound, Why: "No bot or group is named " + r.String() + ".", Closest: t.Nearest}, nil
}

// assigneeOf is the assignee an issue holds.
func assigneeOf(tx *workspace.Tx, people *roster.People, i store.Issue) Assignee {
	a := Assignee{Kind: i.AssigneeKind, ID: i.Assignee, Label: "nobody"}
	switch i.AssigneeKind {
	case store.AssignGroup:
		a.Label = "@" + i.Assignee
	case store.AssignPrincipal:
		a.Label = whoLabel(tx, people, i.Assignee)
	}
	return a
}

// whoLabel names a principal for a reader: "you", "the human", "@fin-bot".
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

// holds reports whether the issue is assigned to the caller or one of its
// groups.
func holds(c workspace.Caller, i store.Issue) bool {
	switch i.AssigneeKind {
	case store.AssignPrincipal:
		return i.Assignee == c.ID
	case store.AssignGroup:
		for _, g := range c.Groups {
			if g == i.Assignee {
				return true
			}
		}
	}
	return false
}
