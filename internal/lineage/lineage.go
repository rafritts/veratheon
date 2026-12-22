// Package lineage stores and reads what an item was made from: other
// items, pointers to things that live elsewhere, or a line of plain text
// (ARCHITECTURE.md section 3, "Lineage"). It is best-effort: a source that
// names nothing is kept as text and said so, never refused.
//
// Both the source verb and note op=write sources=[…] declare through
// Plan and Apply, so the two can never store lineage differently.
package lineage

import (
	"context"
	"database/sql"
	"strconv"
	"strings"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/limits"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/refs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
)

// MaxText is the longest plain-text source kept; longer text is clipped.
const MaxText = 300

// MaxSources is the most sources one call may declare.
const MaxSources = limits.SourcesPerChange

// Thing is one end of a link: an item, a pointer or a line of text.
type Thing struct {
	Kind string // note, doc, table, row, issue, queue, item, pointer, text
	// Key is the note, doc, issue, item or pointer id, the table or queue
	// name, "table/row", or the text.
	Key string
}

// Source is one source as a bot sent it and what it was taken to be.
type Source struct {
	Sent  string
	Thing Thing
	// AsText says why a source that looked like a reference was kept as
	// plain text: "#x names nothing; nearest #y". Empty otherwise.
	AsText string
	// Fresh says the item does not have this source yet.
	Fresh bool
}

// Plan is a declaration about to be stored: the sources resolved, and how
// many the item already has, so a Rule can be checked before anything is
// written.
type Plan struct {
	Sources []Source
	Stored  int // sources the item already has
	New     int // sources in this plan it does not have yet
	Self    int // sources that named the item itself, which are dropped
}

// Total is how many sources the item will have once the plan is applied.
func (p Plan) Total() int { return p.Stored + p.New }

// MakePlan resolves sources for the item from. from.Key is "" for an item
// not stored yet, which then has no sources and cannot name itself.
func MakePlan(ctx context.Context, conn *sql.Conn, rs *refs.Resolver, from Thing, sources []string) (Plan, error) {
	var p Plan
	var err error
	if from.Key != "" {
		if p.Stored, err = store.CountLinksFrom(ctx, conn, from.Kind, from.Key); err != nil {
			return p, err
		}
	}
	seen := map[Thing]bool{}
	for _, s := range sources {
		src, err := ResolveSource(ctx, conn, rs, s)
		if err != nil {
			return p, err
		}
		if from.Key != "" && src.Thing == from {
			p.Self++
			continue
		}
		if seen[src.Thing] {
			continue
		}
		seen[src.Thing] = true
		src.Fresh = true
		if from.Key != "" {
			have, err := store.LinkExists(ctx, conn, from.Kind, from.Key, src.Thing.Kind, src.Thing.Key)
			if err != nil {
				return p, err
			}
			src.Fresh = !have
		}
		if src.Fresh {
			p.New++
		}
		p.Sources = append(p.Sources, src)
	}
	return p, nil
}

// Apply stores the plan's sources for the item from, now stored, at its
// version. It returns how many links were new.
func Apply(ctx context.Context, conn *sql.Conn, p Plan, from Thing, version int, by string, at time.Time) (int, error) {
	added := 0
	for _, s := range p.Sources {
		if s.Thing == from {
			continue
		}
		fresh, err := store.InsertLink(ctx, conn, store.Link{
			FromKind: from.Kind, FromKey: from.Key, FromVersion: version,
			ToKind: s.Thing.Kind, ToKey: s.Thing.Key, DeclaredBy: by, DeclaredAt: at,
		})
		if err != nil {
			return added, err
		}
		if fresh {
			added++
		}
	}
	return added, nil
}

// ResolveSource says what a source names. A #reference resolves as any
// reference does; one that names nothing is kept as text. A bare name is
// a note path, then a doc path, then a table, then a pointer, and
// otherwise plain text.
func ResolveSource(ctx context.Context, conn *sql.Conn, rs *refs.Resolver, s string) (Source, error) {
	s = strings.TrimSpace(s)
	out := Source{Sent: s}
	if r, ok := refs.ParseOne(s); ok && r.Sigil == '#' {
		t, err := rs.Resolve(ctx, r)
		if err != nil {
			return out, err
		}
		if th, ok := fromTarget(t); ok {
			out.Thing = th
			return out, nil
		}
		out.AsText = r.String() + " names nothing"
		if len(t.Nearest) > 0 {
			out.AsText += "; nearest " + t.Nearest[0]
		}
		out.Thing = Thing{Kind: "text", Key: clip(s)}
		return out, nil
	}
	if th, found, err := ResolveName(ctx, conn, s); err != nil || found {
		out.Thing = th
		return out, err
	}
	out.Thing = Thing{Kind: "text", Key: clip(s)}
	return out, nil
}

// ResolveName finds a note or a doc at that exact path, a table of that
// name, or a live pointer of that name, in that order.
func ResolveName(ctx context.Context, conn *sql.Conn, name string) (Thing, bool, error) {
	name = strings.TrimPrefix(strings.TrimSpace(name), "#")
	if name == "" {
		return Thing{}, false, nil
	}
	n, err := store.NoteInfoByPath(ctx, conn, name)
	switch {
	case err == nil:
		return Thing{Kind: "note", Key: strconv.FormatInt(n.ID, 10)}, true, nil
	case obs.CodeOf(err) != obs.NotFound:
		return Thing{}, false, err
	}
	d, err := store.DocInfoByPath(ctx, conn, name)
	switch {
	case err == nil:
		return Thing{Kind: "doc", Key: strconv.FormatInt(d.ID, 10)}, true, nil
	case obs.CodeOf(err) != obs.NotFound:
		return Thing{}, false, err
	}
	if ok, err := store.TableExists(ctx, conn, name); err != nil || ok {
		return Thing{Kind: "table", Key: name}, ok, err
	}
	p, err := store.PointerByName(ctx, conn, name)
	switch {
	case err == nil:
		return Thing{Kind: "pointer", Key: strconv.FormatInt(p.ID, 10)}, true, nil
	case obs.CodeOf(err) != obs.NotFound:
		return Thing{}, false, err
	}
	return Thing{}, false, nil
}

// fromTarget is the thing a resolved reference names, when it names an
// item. Lines and versions of a note or doc name the item.
func fromTarget(t refs.Target) (Thing, bool) {
	switch t.What {
	case refs.Note:
		return Thing{Kind: "note", Key: strconv.FormatInt(t.Note.ID, 10)}, true
	case refs.Doc:
		return Thing{Kind: "doc", Key: strconv.FormatInt(t.Doc.ID, 10)}, true
	case refs.Table:
		return Thing{Kind: "table", Key: t.Table}, true
	case refs.Row:
		return Thing{Kind: "row", Key: t.Table + "/" + t.RowID}, true
	// Work is a source too: a draft is made from the queue item it was
	// written for, a fix from the issue that asked for it. find prints
	// these as #issues/14 and #queues/outreach/14.
	case refs.Issue:
		return Thing{Kind: "issue", Key: strconv.FormatInt(t.Issue.ID, 10)}, true
	case refs.Queue:
		return Thing{Kind: "queue", Key: t.Queue.Name}, true
	case refs.Item:
		return Thing{Kind: "item", Key: strconv.FormatInt(t.Item.ID, 10)}, true
	}
	return Thing{}, false
}

func clip(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) <= MaxText {
		return s
	}
	cut := MaxText
	for cut > 0 && !utf8Start(s[cut]) {
		cut--
	}
	return s[:cut] + "…"
}

func utf8Start(b byte) bool { return b&0xC0 != 0x80 }
