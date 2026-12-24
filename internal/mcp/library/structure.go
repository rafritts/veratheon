package library

import (
	"context"

	"github.com/rafritts/veratheon/internal/store"
	"github.com/rafritts/veratheon/internal/workspace"
)

// recordStructure keeps one change to how the workspace is organised, with
// its value before and after, for watch op=structure and op=digest.
func recordStructure(ctx context.Context, tx *workspace.Tx, kind, target, before, after string) error {
	return store.RecordStructureChange(ctx, tx.Conn, store.StructureChange{At: tx.Now, PrincipalID: tx.Caller.ID,
		Kind: kind, Target: target, Before: before, After: after, RequestID: tx.RequestID, Why: tx.Why})
}
