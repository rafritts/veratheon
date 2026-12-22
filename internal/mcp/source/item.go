package source

import (
	"context"
	"strconv"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/grants"
	"github.com/rafritts/veratheon-tyrant/internal/lineage"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/grantcheck"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/locate"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/note"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/roster"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/refs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// item is what a declare or a trace is about.
type item struct {
	thing   lineage.Thing
	name    string // a note's or doc's path, a table's name, a pointer's name
	version int    // a note's or doc's current version
	pointer store.Pointer
}

// target is what a Grant on the item is decided on. A pointer belongs to
// its area.
func (it item) target() grants.Target {
	switch it.thing.Kind {
	case "note", "doc":
		return grants.Item(it.name)
	case "table":
		return grants.Table(it.name)
	}
	return grants.Area(it.pointer.Area)
}

// findItem resolves an item argument: a note or doc path, a table, a #reference
// (a handle included), or, when pointers is set, a pointer's name. A name
// that is nothing is answered with a refusal offering the closest names,
// built by fix.
func findItem(ctx context.Context, tx *workspace.Tx, gate *grantcheck.Gate, s string, pointers bool, fix func(string) answer.Call) (item, *answer.Answer, error) {
	s = strings.TrimSpace(s)
	if r, ok := refs.ParseOne(s); ok && r.Sigil == '#' {
		t, err := (&refs.Resolver{Conn: tx.Conn, Readable: gate.Readable}).Resolve(ctx, r)
		if err != nil {
			return item{}, nil, err
		}
		switch t.What {
		case refs.Note:
			return item{thing: lineage.Thing{Kind: "note", Key: strconv.FormatInt(t.Note.ID, 10)}, name: t.Note.Path, version: t.Note.Version}, nil, nil
		case refs.Doc:
			return item{thing: lineage.Thing{Kind: "doc", Key: strconv.FormatInt(t.Doc.ID, 10)}, name: t.Doc.Path, version: t.Doc.Version}, nil, nil
		case refs.Table, refs.Row:
			return item{thing: lineage.Thing{Kind: "table", Key: t.Table}, name: t.Table}, nil, nil
		}
		return item{}, notFound(s, t.Nearest, fix), nil
	}
	th, found, err := lineage.ResolveName(ctx, tx.Conn, s)
	if err != nil {
		return item{}, nil, err
	}
	if found && (th.Kind != "pointer" || pointers) {
		it := item{thing: th, name: strings.TrimPrefix(s, "#")}
		switch th.Kind {
		case "note":
			n, err := store.NoteInfoByPath(ctx, tx.Conn, it.name)
			if err != nil {
				return item{}, nil, err
			}
			it.version = n.Version
		case "doc":
			d, err := store.DocInfoByPath(ctx, tx.Conn, it.name)
			if err != nil {
				return item{}, nil, err
			}
			it.version = d.Version
		case "pointer":
			if it.pointer, err = store.PointerByName(ctx, tx.Conn, it.name); err != nil {
				return item{}, nil, err
			}
			it.name = it.pointer.Name
		}
		return it, nil, nil
	}
	closest, err := note.Closest(ctx, tx, gate, s)
	if err != nil {
		return item{}, nil, err
	}
	if pointers {
		names, err := store.PointerNames(ctx, tx.Conn)
		if err != nil {
			return item{}, nil, err
		}
		closest = append(closest, refs.Nearest(s, names, 2)...)
	}
	return item{}, notFound(s, closest, fix), nil
}

func notFound(s string, closest []string, fix func(string) answer.Call) *answer.Answer {
	for i, c := range closest {
		closest[i] = strings.TrimPrefix(c, "#")
	}
	r := &answer.Refusal{Code: obs.NotFound, Why: "There is no note, doc, table or pointer called " + s + ".", Closest: closest}
	if len(closest) > 0 {
		f := fix(closest[0])
		r.Fix = &f
	}
	return &answer.Answer{Refusal: r, Next: []answer.Call{answer.LookAt("")}}
}

// visible says whether the caller may read a thing lineage shows: a note
// by its folder, a table by its Grants, a pointer by its area's folder,
// an issue or a queue item by its folder.
func visible(ctx context.Context, tx *workspace.Tx, gate *grantcheck.Gate) lineage.Visible {
	return func(kind, name string) (bool, error) {
		switch kind {
		case "note":
			return gate.Readable(name)
		case "table":
			return tx.May(grants.Read, grants.Table(name)), nil
		case "folder":
			return tx.May(grants.Read, grants.Folder(name)), nil
		}
		a, err := store.AreaByName(ctx, tx.Conn, name)
		if obs.CodeOf(err) == obs.NotFound {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		return tx.May(grants.Read, grants.Folder(a.Folder)), nil
	}
}

// where is the where: line for an item: its area and custodian.
func where(ctx context.Context, tx *workspace.Tx, people *roster.People, it item) (string, error) {
	switch it.thing.Kind {
	case "note", "doc":
		pl, err := locate.Path(ctx, tx, people, it.name)
		return pl.String(), err
	case "table":
		pl, err := locate.Table(ctx, tx, people, it.name)
		return "table " + it.name + " · " + pl.String(), err
	}
	return areaWhere(ctx, tx, people, it.pointer.Area)
}

// areaWhere is "area general · custodian librarian-bot".
func areaWhere(ctx context.Context, tx *workspace.Tx, people *roster.People, area string) (string, error) {
	a, err := store.AreaByName(ctx, tx.Conn, area)
	if err != nil {
		return "", err
	}
	pl, err := locate.Path(ctx, tx, people, a.Folder)
	return pl.String(), err
}
