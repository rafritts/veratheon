package look

import (
	"context"
	"strconv"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/store"
)

// maxReferrers is how many referring notes a look names.
const maxReferrers = 5

// itemRef names a note or a doc for the lines every item view shares.
type itemRef struct {
	kind string // note, doc or table
	id   int64
	path string
	name string // a table's name, its key in v_links
}

func (it itemRef) key() string {
	if it.name != "" {
		return it.name
	}
	return strconv.FormatInt(it.id, 10)
}

// referredBy is the "what refers to it" line of a note or doc: the live
// notes whose current version refers to it, by path or through a handle,
// from the references stored with every write. Notes the caller may not
// read are counted, not named.
func (v *viewer) referredBy(ctx context.Context, it itemRef) (string, error) {
	self := int64(0)
	if it.kind == "note" {
		self = it.id
	}
	list, err := store.ReferrersOf(ctx, v.tx.Conn, it.path, it.kind, it.id, self)
	if err != nil {
		return "", err
	}
	if len(list) == 0 {
		return "no other note", nil
	}
	return v.namedReferrers(list)
}

// namedReferrers names the referring notes the caller may read, up to
// maxReferrers, and counts the rest.
func (v *viewer) namedReferrers(list []store.Referrer) (string, error) {
	var shown []string
	hidden := 0
	for _, r := range list {
		ok, err := v.gate.Readable(r.Path)
		if err != nil {
			return "", err
		}
		switch {
		case !ok:
			hidden++
		case len(shown) < maxReferrers:
			shown = append(shown, r.Path)
		}
	}
	s := answer.Count(len(list), "note")
	var parts []string
	parts = append(parts, shown...)
	if more := len(list) - hidden - len(shown); more > 0 {
		parts = append(parts, strconv.Itoa(more)+" more")
	}
	if hidden > 0 {
		parts = append(parts, strconv.Itoa(hidden)+" you hold no Grant to read")
	}
	return s + " (" + strings.Join(parts, ", ") + ")", nil
}

// handlesOn is the handles line of a note or doc: "#q3 (lines 21–34, by
// sales-bot)", "" when it has none.
func (v *viewer) handlesOn(ctx context.Context, it itemRef) (string, error) {
	hs, err := store.HandlesOn(ctx, v.tx.Conn, it.kind, it.key())
	if err != nil || len(hs) == 0 {
		return "", err
	}
	var parts []string
	for i, h := range hs {
		if i == maxReferrers {
			parts = append(parts, strconv.Itoa(len(hs)-maxReferrers)+" more")
			break
		}
		what := ""
		switch {
		case h.LineFrom > 0:
			what = "lines " + strconv.Itoa(h.LineFrom) + "–" + strconv.Itoa(h.LineTo) + ", "
		case h.Version > 0:
			what = "version " + strconv.Itoa(h.Version) + ", "
		}
		parts = append(parts, "#"+h.Name+" ("+what+"by "+v.people.Who(v.tx, h.MadeBy)+")")
	}
	return strings.Join(parts, " · "), nil
}

// lineage is the sources line of a note or doc: how many sources it
// declares and how many items name it as theirs.
func (v *viewer) lineage(ctx context.Context, it itemRef) (string, error) {
	from, err := store.CountLinksFrom(ctx, v.tx.Conn, it.kind, it.key())
	if err != nil {
		return "", err
	}
	_, to, err := store.LinksTo(ctx, v.tx.Conn, it.kind, it.key(), 0)
	if err != nil {
		return "", err
	}
	s := "none declared"
	if from > 0 {
		s = strconv.Itoa(from) + " declared"
	}
	if to > 0 {
		s += " · source of " + answer.Count(to, "item")
	}
	return s, nil
}
