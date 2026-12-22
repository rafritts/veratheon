package lineage

import (
	"context"
	"database/sql"
	"strconv"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
)

// Visible says whether the caller may read a thing: kind is note (name is
// a path), table, area (for a pointer, which belongs to an area), or
// folder (issues/, or queues/<name>/ for a queue and its items).
type Visible func(kind, name string) (bool, error)

// Shown is a thing as an answer names it.
type Shown struct {
	Thing   Thing
	Kind    string // note, doc, table, row, issue, queue, item, pointer, text
	Name    string // a path, a table, "leads/42", "issues/14", "queues/outreach/14", a pointer's name, the quoted text
	Detail  string // "removed", "github · https://…", "unpointed"
	Hidden  bool   // the caller may not read it; Name and Detail are then empty and Removed false
	Removed bool   // a removed note or doc, or an unpointed pointer
}

// Line is the shown thing on one line: `general/a (note)`,
// `pr-42 (pointer · github · https://…)`, `"the October call" (text)`.
func (s Shown) Line() string {
	if s.Hidden {
		if strings.IndexByte("aeiou", s.Kind[0]) >= 0 {
			return "an " + s.Kind + " you hold no Grant to read"
		}
		return "a " + s.Kind + " you hold no Grant to read"
	}
	d := s.Kind
	if s.Detail != "" {
		d += " · " + s.Detail
	}
	return s.Name + " (" + d + ")"
}

// Show finds what a thing is now, as the caller may see it.
func Show(ctx context.Context, conn *sql.Conn, th Thing, can Visible) (Shown, error) {
	s := Shown{Thing: th, Kind: th.Kind}
	switch th.Kind {
	case "text":
		s.Name = strconv.Quote(th.Key)
		return s, nil
	case "note":
		id, err := strconv.ParseInt(th.Key, 10, 64)
		if err != nil {
			return s, obs.E(obs.Internal, "a link names a note by a bad id", err)
		}
		path, removed, err := store.NotePathByID(ctx, conn, id)
		if err != nil {
			return s, err
		}
		s.Name, s.Removed = path, removed
		if removed {
			s.Detail = "removed"
		}
		return hide(s, can, "note", path)
	case "doc":
		id, err := strconv.ParseInt(th.Key, 10, 64)
		if err != nil {
			return s, obs.E(obs.Internal, "a link names a doc by a bad id", err)
		}
		d, err := store.DocInfoByID(ctx, conn, id)
		if err != nil {
			return s, err
		}
		s.Name, s.Removed = d.Path, d.Removed
		if d.Removed {
			s.Detail = "removed"
		}
		return hide(s, can, "note", d.Path)
	case "table", "row":
		s.Name = th.Key
		table, _, _ := strings.Cut(th.Key, "/")
		ok, err := store.TableExists(ctx, conn, table)
		if err != nil {
			return s, err
		}
		if !ok {
			s.Detail, s.Removed = "no longer exists", true
		}
		return hide(s, can, "table", table)
	case "pointer":
		id, err := strconv.ParseInt(th.Key, 10, 64)
		if err != nil {
			return s, obs.E(obs.Internal, "a link names a pointer by a bad id", err)
		}
		p, err := store.PointerByID(ctx, conn, id)
		if err != nil {
			return s, err
		}
		s.Name, s.Detail, s.Removed = p.Name, p.System+" · "+clipTo(p.Address, 80), p.Removed
		if p.Removed {
			s.Detail = "unpointed"
		}
		return hide(s, can, "area", p.Area)
	case "issue", "queue", "item":
		return showWork(ctx, conn, s, can)
	}
	return s, obs.E(obs.Internal, "a link of an unknown kind", nil)
}

func hide(s Shown, can Visible, kind, name string) (Shown, error) {
	if can == nil {
		return s, nil
	}
	ok, err := can(kind, name)
	if err != nil || ok {
		return s, err
	}
	// Nothing but the kind: not even whether it is still there.
	s.Hidden, s.Name, s.Detail, s.Removed = true, "", "", false
	return s, nil
}

func clipTo(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8Start(s[n]) {
		n--
	}
	return s[:n] + "…"
}
