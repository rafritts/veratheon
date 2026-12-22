package refs

import (
	"context"
	"strconv"
	"unicode"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
)

// MaxHandleName is the longest name a handle may have.
const MaxHandleName = 40

// IsHandleName reports whether s can be a handle's name: a letter, then
// letters, digits, - and _. No / or ., so a handle never looks like a path.
func IsHandleName(s string) bool {
	if s == "" || len(s) > MaxHandleName {
		return false
	}
	for i, r := range s {
		switch {
		case i == 0 && !unicode.IsLetter(r):
			return false
		case unicode.IsLetter(r) || unicode.IsDigit(r) || r == '-' || r == '_':
		default:
			return false
		}
	}
	return true
}

// handle resolves what h names now. A handle to a note or doc that was removed,
// or to a table that was dropped, resolves to Missing with Handle set.
func (rs *Resolver) handle(ctx context.Context, t Target, h store.Handle) (Target, error) {
	t.Handle = &h
	switch h.Kind {
	case "note":
		id, err := strconv.ParseInt(h.Target, 10, 64)
		if err != nil {
			return t, obs.E(obs.Internal, "handle names a note by a bad id", err)
		}
		n, err := store.NoteInfoByID(ctx, rs.Conn, id)
		if obs.CodeOf(err) == obs.NotFound {
			return t, nil
		}
		if err != nil {
			return t, err
		}
		t.What, t.Note = Note, n
		t.Named = Ref{Sigil: '#', Name: n.Path, From: h.LineFrom, To: h.LineTo, Version: h.Version, Line: t.Ref.Line}
		return t, nil
	case "doc":
		id, err := strconv.ParseInt(h.Target, 10, 64)
		if err != nil {
			return t, obs.E(obs.Internal, "handle names a doc by a bad id", err)
		}
		d, err := store.DocInfoByID(ctx, rs.Conn, id)
		if obs.CodeOf(err) == obs.NotFound || err == nil && d.Removed {
			return t, nil
		}
		if err != nil {
			return t, err
		}
		t.What, t.Doc = Doc, d
		t.Named = Ref{Sigil: '#', Name: d.Path, From: h.LineFrom, To: h.LineTo, Version: h.Version, Line: t.Ref.Line}
		return t, nil
	case "table", "row":
		ok, err := store.TableExists(ctx, rs.Conn, h.Target)
		if err != nil || !ok {
			return t, err
		}
		t.What, t.Table, t.RowID = Table, h.Target, h.RowID
		name := h.Target
		if h.Kind == "row" {
			t.What, name = Row, h.Target+"/"+h.RowID
		}
		t.Named = Ref{Sigil: '#', Name: name, Line: t.Ref.Line}
		return t, nil
	}
	return t, obs.E(obs.Internal, "handle of an unknown kind", nil)
}
