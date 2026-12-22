package workspace

import (
	"context"

	"github.com/rafritts/veratheon-tyrant/internal/grants"
)

// Allower decides whether the caller of tx may act at level on target.
type Allower interface {
	Can(ctx context.Context, tx *Tx, level grants.Level, target grants.Target) (grants.Decision, error)
}

// grantRules is the Allower every Service has unless told otherwise.
type grantRules struct{}

func (grantRules) Can(ctx context.Context, tx *Tx, level grants.Level, target grants.Target) (grants.Decision, error) {
	who := grants.Who{ID: tx.Caller.ID, Name: tx.Caller.Name, Kind: tx.Caller.Kind, Rank: tx.Caller.Rank, Groups: tx.Caller.Groups}
	return grants.Decide(ctx, tx.Conn, who, level, target)
}
