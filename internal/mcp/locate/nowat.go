package locate

import (
	"context"

	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// NowAt is where the note or doc of this kind that was at path is now,
// when it moved or names path as its source and readable says the caller
// may read it; "" when there is none.
func NowAt(ctx context.Context, tx *workspace.Tx, readable func(path string) (bool, error), kind, path string) (string, error) {
	list, err := store.FormerHolders(ctx, tx.Conn, path)
	if err != nil {
		return "", err
	}
	for _, f := range list {
		if f.Kind != kind {
			continue
		}
		if ok, err := readable(f.Path); err != nil {
			return "", err
		} else if ok {
			return f.Path, nil
		}
	}
	return "", nil
}
