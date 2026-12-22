package library

import (
	"context"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

var leaveOp = verb.Op{
	Name:    "leave",
	Summary: "Take a bot or guest out of a group. Says what it loses.",
	Args:    memberArgs,
	Mutates: true,
	Rank:    rank,
	Build: func(args verb.Args) (verb.Work, error) {
		m, err := readMemberArgs(args)
		if err != nil {
			return verb.Work{}, err
		}
		return verb.Work{Target: "@" + m.group, Run: func(ctx context.Context, tx *workspace.Tx) (answer.Answer, error) {
			return memberChange(ctx, tx, m, "leave", func(p store.Principal, g store.Group) (bool, error) {
				left, err := store.RemoveMember(ctx, tx.Conn, g.Name, p.ID)
				if err != nil || !left {
					return left, err
				}
				return true, recordStructure(ctx, tx, store.StructMembership, "@"+p.Name+" in group "+g.Name, "member", "")
			})
		}}, nil
	},
}
