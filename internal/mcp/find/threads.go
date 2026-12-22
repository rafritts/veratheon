package find

import (
	"context"
	"fmt"
	"strconv"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/comment"
	"github.com/rafritts/veratheon-tyrant/internal/search"
	"github.com/rafritts/veratheon-tyrant/internal/store"
)

// A hit whose open threads hold the words of the search shows the comment
// that does, under it: "1 open thread" alone hid that the answer was said
// in a comment on the note.

// saidLine is a comment shown under a hit: its thread, as a bot names it,
// and its line holding the words.
type saidLine struct {
	thread string
	line   search.Passage
}

// threadSaid finds the first comment in the open threads on a note, doc or
// the rows shown of a table hit that holds the words of the search.
func (s *searcher) threadSaid(ctx context.Context, h *shown, terms []search.Term) error {
	if len(terms) == 0 || s.visitor() {
		return nil
	}
	var kind string
	var anchors []string
	switch {
	case h.rows != nil:
		kind = comment.OnRow
		for _, r := range h.rows.rows {
			anchors = append(anchors, h.rows.table+"/"+r.key)
		}
	case h.threads > 0 && (h.e.Kind == kindNote || h.e.Kind == kindDoc):
		kind, anchors = h.e.Kind, []string{h.e.Name}
	default:
		return nil
	}
	said, err := store.OpenThreadSaid(ctx, s.tx.Conn, kind, anchors)
	if err != nil {
		return err
	}
	for _, c := range said {
		t, ok := s.thread(ctx, strconv.FormatInt(c.Thread, 10))
		if !ok || !comment.ThreadReadable(s.tx, t) {
			continue
		}
		if p := search.Passages(c.Body, terms, 1, lineWidth); len(p) > 0 {
			h.said = &saidLine{thread: fmt.Sprintf("c%d", c.Thread), line: p[0]}
			return nil
		}
	}
	return nil
}

// anchorWords marks the terms a comment's thread anchor (the path or
// table it is on) holds: they count for the comment at anchorWeight, as
// the comment's own words do in full.
func (s *searcher) anchorWords(ctx context.Context, ms []match, h *hit) {
	t, ok := s.thread(ctx, h.e.Scope)
	if !ok || t.Anchor == "" {
		return
	}
	words := search.Words(t.Anchor)
	for i, m := range ms {
		if h.mask&(1<<i) == 0 && matchesAny(m.term, words) {
			h.onAnchor |= 1 << i
		}
	}
}
