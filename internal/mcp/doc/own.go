package doc

import (
	"context"

	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// ownWindow is how many of the latest versions ownLatest looks back over.
// A longer run of the caller's own descriptions is read as not its own,
// which only means it sends based_on as anyone else would.
const ownWindow = 50

// ownLatest says whether the caller made the doc's bytes as they now are,
// so that revising it needs no based_on: the latest versions are all the
// caller's, made by create, revise or describe, and at least one of them
// brought the bytes. It reads the stored versions, so a later change by
// anyone else, an undo or a restore ends the run.
func ownLatest(ctx context.Context, tx *workspace.Tx, cur store.Doc) (bool, error) {
	if cur.Author != tx.Caller.ID {
		return false, nil
	}
	vs, err := store.DocVersions(ctx, tx.Conn, cur.ID, max(0, cur.Version-ownWindow), ownWindow)
	if err != nil {
		return false, err
	}
	for i := len(vs) - 1; i >= 0; i-- {
		v := vs[i]
		if v.Author != tx.Caller.ID {
			return false, nil
		}
		switch v.Event {
		case store.DocCreate, store.DocRevise:
			return true, nil
		case store.DocDescribe:
			continue
		}
		return false, nil
	}
	return false, nil
}
