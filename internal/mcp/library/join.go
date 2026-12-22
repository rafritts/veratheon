package library

import (
	"context"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

var joinOp = verb.Op{
	Name:    "join",
	Summary: "Put a bot or guest in a group. Says what it gains through the group's Grants.",
	Args:    memberArgs,
	Mutates: true,
	Rank:    rank,
	Build: func(args verb.Args) (verb.Work, error) {
		m, err := readMemberArgs(args)
		if err != nil {
			return verb.Work{}, err
		}
		return verb.Work{Target: "@" + m.group, Run: func(ctx context.Context, tx *workspace.Tx) (answer.Answer, error) {
			return memberChange(ctx, tx, m, "join", func(p store.Principal, g store.Group) (bool, error) {
				ids, err := store.GroupMembers(ctx, tx.Conn, g.Name)
				if err != nil {
					return false, err
				}
				for _, id := range ids {
					if id == p.ID {
						return false, nil
					}
				}
				if err := store.AddMember(ctx, tx.Conn, g.Name, p.ID, tx.Now); err != nil {
					return false, err
				}
				return true, recordStructure(ctx, tx, store.StructMembership, "@"+p.Name+" in group "+g.Name, "", "member")
			})
		}}, nil
	},
}
