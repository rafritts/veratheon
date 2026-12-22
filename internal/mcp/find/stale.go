package find

import (
	"context"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/itempath"
	"github.com/rafritts/veratheon-tyrant/internal/store"
)

// Current material ranks above stale, and a stale hit says why on its
// line. Stale is read from structure, never guessed from prose: an
// archived area; a folder named as an archive (archive/, old material's
// usual home); a note a reference marks replaced ("replaced by #x" in it,
// or "replaces #it" in a note the caller may read: VERATHEON_APP.md,
// "References in notes"); a drafts folder, which ranks a little lower and
// is not stale.

// Stale factors: what a stale hit's rank is multiplied by.
const (
	factorStale = 0.5
	factorDraft = 0.8
)

// archiveSegments are folder names that say what is under them is kept
// for reference; draftSegments say it is not yet done.
var (
	archiveSegments = map[string]bool{"archive": true, "archives": true, "archived": true, "deprecated": true,
		"obsolete": true, "superseded": true, "retired": true}
	draftSegments = map[string]bool{"draft": true, "drafts": true}
)

// staleness is why a hit is stale, if it is.
type staleness struct {
	area       string // the archived area it lies in
	folder     string // the archive-named folder it lies under: "archive/"
	replacedBy string // what replaces it; "" when nothing does
	replaced   bool
	draft      bool
}

func (st staleness) stale() bool { return st.area != "" || st.folder != "" || st.replaced }

// current says whether current=true keeps it: neither stale nor a draft.
func (st staleness) current() bool { return !st.stale() && !st.draft }

func (st staleness) factor() float64 {
	switch {
	case st.stale():
		return factorStale
	case st.draft:
		return factorDraft
	}
	return 1
}

// mark is what a hit's line says of it: "replaced by #x", "in archive/",
// "in archived area x", "draft".
func (st staleness) mark() string {
	var parts []string
	switch {
	case st.replacedBy != "":
		parts = append(parts, "replaced by #"+st.replacedBy)
	case st.replaced:
		parts = append(parts, "replaced")
	}
	switch {
	case st.area != "":
		parts = append(parts, "in archived area "+st.area)
	case st.folder != "" && !st.replaced:
		parts = append(parts, "in "+st.folder)
	}
	if st.draft && len(parts) == 0 {
		parts = append(parts, "draft")
	}
	return strings.Join(parts, " · ")
}

// staleOf places a hit: its archived area, archive or drafts folder, and
// what replaces it.
func (s *searcher) staleOf(ctx context.Context, h *hit) error {
	if s.archived(h.area) {
		h.stale.area = h.area
	}
	path := h.e.Name
	switch h.e.Kind {
	case kindNote, kindDoc:
	case kindComment:
		path, _ = s.anchorPath(ctx, h.e)
	default:
		return nil
	}
	folders := strings.Split(itempath.FolderOf(path), "/")
	for i, seg := range folders {
		seg = strings.ToLower(seg)
		if archiveSegments[seg] && h.stale.folder == "" {
			h.stale.folder = strings.Join(folders[:i+1], "/") + "/"
		}
		if draftSegments[seg] {
			h.stale.draft = true
		}
	}
	if h.e.Kind == kindComment {
		return nil
	}
	by, err := s.replacement(ctx, path)
	if err != nil {
		return err
	}
	h.stale.replaced, h.stale.replacedBy = by.replaced, by.by
	return nil
}

type replacedBy struct {
	replaced bool
	by       string // named only when the caller may read it, or the note itself names it
}

// replacement says whether a reference marks path replaced, reading every
// such reference once per search.
func (s *searcher) replacement(ctx context.Context, path string) (replacedBy, error) {
	if s.replaced == nil {
		s.replaced = map[string]replacedBy{}
		list, err := store.Replacements(ctx, s.tx.Conn)
		if err != nil {
			return replacedBy{}, err
		}
		for _, r := range list {
			switch r.Relation {
			case store.RelationReplacedBy:
				// The note names what replaces it in its own text.
				s.replaced[r.Path] = replacedBy{replaced: true, by: r.Name}
			case store.RelationReplaces:
				if _, said := s.replaced[r.Name]; said {
					continue
				}
				ok, err := s.readableName(r.Path)
				if err != nil {
					return replacedBy{}, err
				}
				if ok {
					s.replaced[r.Name] = replacedBy{replaced: true, by: r.Path}
				}
			}
		}
	}
	return s.replaced[path], nil
}

// readableName says whether the caller may read the note or doc at path.
func (s *searcher) readableName(path string) (bool, error) {
	if s.visitor() {
		return true, nil
	}
	return s.gate.Readable(path)
}
