package library

import (
	"context"

	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// recordStructure keeps one change to how the workspace is organised, with
// its value before and after, for watch op=structure and op=digest.
func recordStructure(ctx context.Context, tx *workspace.Tx, kind, target, before, after string) error {
	return store.RecordStructureChange(ctx, tx.Conn, store.StructureChange{At: tx.Now, PrincipalID: tx.Caller.ID,
		Kind: kind, Target: target, Before: before, After: after, RequestID: tx.RequestID, Why: tx.Why})
}

// grantTarget is how a structure change names a Grant: "group crew on area ops".
func grantTarget(w who, on string) string { return w.String() + " on " + on }

// recordEviction keeps what an eviction took from the bot: its place in
// each group, each Grant made to it by name, and its custody.
func recordEviction(ctx context.Context, tx *workspace.Tx, p store.Principal, groups []string, byName []store.Grant, held []store.Custody) error {
	w := who{bot: &p}
	for _, g := range groups {
		if g == store.GroupEveryone {
			continue
		}
		if err := recordStructure(ctx, tx, store.StructMembership, "@"+p.Name+" in group "+g, "member", ""); err != nil {
			return err
		}
	}
	for _, g := range byName {
		if g.PrincipalID != p.ID {
			continue
		}
		if err := recordStructure(ctx, tx, store.StructGrant, grantTarget(w, onText(g)), g.Level, ""); err != nil {
			return err
		}
	}
	for _, c := range held {
		if err := recordStructure(ctx, tx, store.StructCustody, c.Kind+" "+c.Target, p.Name, "nobody named"); err != nil {
			return err
		}
	}
	if p.Rank == store.RankLibrarian || p.Rank == store.RankChiefOfStaff {
		return recordStructure(ctx, tx, store.StructRank, rankWord(p), p.Name, "")
	}
	return nil
}
