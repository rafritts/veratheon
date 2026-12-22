package plans

import (
	"context"
	"io"
	"strings"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/blobs"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

// CapBlobs wraps blob storage so that no bytes are stored, and no upload
// address issued, that would take a workspace past its plan's cap on blob
// bytes. What is stored is counted by listing the workspace's folder, which
// is done only when bytes are about to be added.
func (b *Book) CapBlobs(s blobs.Store) blobs.Store { return cappedBlobs{Store: s, book: b} }

type cappedBlobs struct {
	blobs.Store
	book *Book
}

func (c cappedBlobs) SignPut(ctx context.Context, key string, size int64, typ string, ttl time.Duration) (blobs.Upload, error) {
	if err := c.room(ctx, key, size); err != nil {
		return blobs.Upload{}, err
	}
	return c.Store.SignPut(ctx, key, size, typ, ttl)
}

func (c cappedBlobs) Put(ctx context.Context, key string, r io.Reader, size int64, typ string) error {
	if err := c.room(ctx, key, size); err != nil {
		return err
	}
	return c.Store.Put(ctx, key, r, size, typ)
}

func (c cappedBlobs) room(ctx context.Context, key string, size int64) error {
	workspaceID, _, ok := strings.Cut(key, "/")
	if !ok {
		return nil
	}
	a := c.book.Cached(workspaceID)
	if a.Known && a.Caps != nil && a.Caps.MaxBlobBytes == 0 {
		// A plan's blob cap of 0 is no docs at all (the demo plan's); only
		// the no-plan defaults read 0 as no cap.
		return obs.E(obs.SizeCap, "plan holds no docs", &CapError{Cap: BlobBytes, Adding: size})
	}
	limit := c.book.Limits(a)[BlobBytes]
	if !a.Known || limit <= 0 {
		return nil
	}
	used, err := StoredBytes(ctx, c.Store, workspaceID)
	if err != nil {
		return err
	}
	if used+size > limit {
		return obs.E(obs.SizeCap, "blob bytes at their cap", &CapError{Cap: BlobBytes, Used: used, Limit: limit, Adding: size, NoPlan: a.Caps == nil})
	}
	return nil
}

// StoredBytes is the size of everything in a workspace's blob folder.
func StoredBytes(ctx context.Context, s blobs.Store, workspaceID string) (int64, error) {
	objs, err := s.List(ctx, blobs.Prefix(workspaceID))
	if err != nil {
		return 0, err
	}
	var n int64
	for _, o := range objs {
		n += o.Size
	}
	return n, nil
}
