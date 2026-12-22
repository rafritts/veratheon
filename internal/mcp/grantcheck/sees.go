package grantcheck

import (
	"github.com/rafritts/veratheon-tyrant/internal/grants"
	"github.com/rafritts/veratheon-tyrant/internal/refs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// Sees is the resolver's Sees for the caller: "#14 in sales_leads" links
// only when the caller holds read on the table, on the queue's folder or
// on issues/, as #sales_leads/14 would be read under, and never for a
// visitor when it names work (an issue or a queue's item), which a
// visitor is never shown. Anything else is prose to the caller.
func Sees(tx *workspace.Tx) func(refs.Target) (bool, error) {
	return func(t refs.Target) (bool, error) {
		visitor := tx.Caller.Kind == store.KindVisitor
		switch t.What {
		case refs.Row:
			return tx.May(grants.Read, grants.Table(t.Table)), nil
		case refs.Issue:
			return !visitor && tx.May(grants.Read, grants.Folder(store.FolderIssue)), nil
		case refs.Item:
			return !visitor && tx.May(grants.Read, grants.Folder(store.FolderQueue+t.Item.Queue+"/")), nil
		}
		return false, nil
	}
}
