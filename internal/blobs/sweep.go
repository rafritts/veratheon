package blobs

import (
	"context"
	"time"
)

// OrphanAge is how long a blob nothing references is kept before the sweep
// removes it (VERATHEON_APP.md section 8). It covers an upload begun and
// never committed, and the bytes of a doc add whose write was refused: the
// bytes are stored before the row, so a blob without a row is normal for a
// while.
const OrphanAge = 7 * 24 * time.Hour

// Sweep deletes the blobs of one workspace that keep does not name and
// that were stored more than OrphanAge before now. keep is the set of
// hashes some doc version references, read from the workspace file before
// the listing. It returns how many blobs were deleted.
//
// A doc filed while the sweep runs can name bytes that were an orphan a
// moment ago. The doc verb checks after its write is accepted that its blob
// is still there and stores it again if not, so the sweep need not lock.
func Sweep(ctx context.Context, s Store, workspaceID string, keep map[string]bool, now time.Time) (int, error) {
	objs, err := s.List(ctx, Prefix(workspaceID))
	if err != nil {
		return 0, err
	}
	deleted := 0
	for _, o := range objs {
		if h := HashOfKey(o.Key); h != "" && keep[h] {
			continue
		}
		if now.Sub(o.Modified) <= OrphanAge {
			continue
		}
		if err := ctx.Err(); err != nil {
			return deleted, err
		}
		if err := s.Delete(ctx, o.Key); err != nil {
			return deleted, err
		}
		deleted++
	}
	return deleted, nil
}
