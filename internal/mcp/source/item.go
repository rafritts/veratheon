package source

import (
	"context"
	"strconv"
	"strings"

	"github.com/rafritts/veratheon/internal/lineage"
	"github.com/rafritts/veratheon/internal/mcp/answer"
	"github.com/rafritts/veratheon/internal/mcp/locate"
	"github.com/rafritts/veratheon/internal/mcp/note"
	"github.com/rafritts/veratheon/internal/obs"
	"github.com/rafritts/veratheon/internal/refs"
	"github.com/rafritts/veratheon/internal/store"
	"github.com/rafritts/veratheon/internal/workspace"
)

// item is what a declare or a trace is about.
type item struct {
	thing   lineage.Thing
	name    string // a note's or doc's path, a table's name, a pointer's name
	version int    // a note's or doc's current version
	pointer store.Pointer
}

// findItem resolves an item argument: a note or doc path, a table, a #reference
// (a handle included), or, when pointers is set, a pointer's name.
func findItem(ctx context.Context, tx *workspace.Tx, s string, pointers bool, fix func(string) answer.Call) (item, *answer.Answer, error) {
	s = strings.TrimSpace(s)
	if r, ok := refs.ParseOne(s); ok && r.Sigil == '#' {
		t, err := (&refs.Resolver{Conn: tx.Conn}).Resolve(ctx, r)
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
	closest, err := note.Closest(ctx, tx, s)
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

// where is the where: line for an item: its area.
func where(ctx context.Context, tx *workspace.Tx, it item) (string, error) {
	switch it.thing.Kind {
	case "note", "doc":
		pl, err := locate.Path(ctx, tx, it.name)
		return pl.String(), err
	case "table":
		pl, err := locate.Table(ctx, tx, it.name)
		return "table " + it.name + " · " + pl.String(), err
	}
	return areaWhere(ctx, tx, it.pointer.Area)
}

func areaWhere(ctx context.Context, tx *workspace.Tx, area string) (string, error) {
	a, err := store.AreaByName(ctx, tx.Conn, area)
	if err != nil {
		return "", err
	}
	pl, err := locate.Path(ctx, tx, a.Folder)
	return pl.String(), err
}
