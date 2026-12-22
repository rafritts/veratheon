package doc

import (
	"bytes"
	"context"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/blobs"
	"github.com/rafritts/veratheon-tyrant/internal/extract"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// putInline stores bytes sent in the call under their content name,
// unless they are there already.
func (d *deps) putInline(ctx context.Context, workspaceID string, in inline, typ string) error {
	key := blobs.Key(workspaceID, in.sha256)
	_, err := d.blobs.Head(ctx, key)
	if obs.CodeOf(err) != obs.NotFound {
		return err
	}
	return d.blobs.Put(ctx, key, bytes.NewReader(in.data), int64(len(in.data)), typ)
}

// textOf is the text of bytes with this hash: what an earlier version with
// the same bytes already has, else what extraction finds in read().
func textOf(ctx context.Context, tx *workspace.Tx, sha256 string, extractNow func() extract.Result) (store.DocText, error) {
	t, found, err := store.TextOfHash(ctx, tx.Conn, sha256)
	if err != nil || found {
		return t, err
	}
	r := extractNow()
	return store.DocText{Text: r.Text, HasText: r.OK, Note: r.Note}, nil
}

// withText puts extracted text on a doc about to be stored.
func withText(d store.Doc, t store.DocText) store.Doc {
	d.Text, d.HasText, d.TextNote = t.Text, t.HasText, t.Note
	return d
}

// pageCount is how many pages a PDF's text marks; 0 for other text.
func pageCount(text string) int {
	n := 0
	for _, l := range strings.Split(text, "\n") {
		if p, ok := extract.IsPageMark(l); ok && p > n {
			n = p
		}
	}
	return n
}

// shortHash is the start of a hash, enough to tell blobs apart by eye.
func shortHash(h string) string {
	if len(h) > 12 {
		return h[:12]
	}
	return h
}

// reportAfter records a failure in work done after a change was accepted.
// The change stands, so the bot's answer is not replaced by a refusal.
func reportAfter(ctx context.Context, what string, err error) { obs.Fail(ctx, what, err) }
