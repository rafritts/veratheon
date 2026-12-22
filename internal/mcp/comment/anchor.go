package comment

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/grants"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/grantcheck"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/itempath"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/markdown"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/roster"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/refs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// Anchor kinds, as stored.
const (
	OnBoard     = "board"
	OnNote      = "note"
	OnDoc       = "doc"
	OnFolder    = "folder"
	OnArea      = "area"
	OnTable     = "table"
	OnRow       = "row"
	OnPrincipal = "principal"
	OnGroup     = "group"
)

// Spec is an anchor as a caller wrote it, checked for shape but not yet
// looked up: "#finance/q3 L21-34", "finance/q3", "finance/", "@sales-bot",
// "#leads/42", "board".
type Spec struct {
	board  bool
	folder string
	ref    refs.Ref
}

// ParseSpec reads an anchor argument. "" and "board" are the board.
func ParseSpec(arg, s string) (Spec, error) {
	s = strings.TrimSpace(s)
	if s == "" || strings.EqualFold(s, "board") {
		return Spec{board: true}, nil
	}
	if strings.HasSuffix(s, "/") {
		f, err := itempath.CleanFolder(arg, strings.TrimPrefix(s, "#"))
		if err != nil {
			return Spec{}, err
		}
		if f == "" {
			return Spec{board: true}, nil
		}
		return Spec{folder: f}, nil
	}
	if s[0] != '@' && s[0] != '#' {
		s = "#" + strings.TrimLeft(s, "/")
	}
	r, ok := refs.ParseOne(s)
	if !ok {
		return Spec{}, obs.Ef(obs.BadRequest, nil,
			"argument %s must be a note or doc path (finance/q3, finance/q3 L21-34, finance/q3 v7), a folder ending in /, an area, #table, #table/42, @bot, @group or board", arg)
	}
	return Spec{ref: r}, nil
}

// Anchor is what a thread is on, looked up in the file.
type Anchor struct {
	Kind     string
	Name     string // path, folder, area, table, table/key, principal id or group name
	Label    string // how a bot writes it: "#finance/q3 L21-34", "@sales-bot", "finance/", "area finance"
	From, To int    // lines, 0 when not on lines
	Version  int    // the item's version when anchored on lines or a version
	Quoted   string // the anchored lines at Version
}

// Target is the Grant a reader needs to see the anchor; ok is false for
// anchors anyone may read (the board, a bot, a group).
func (a Anchor) Target() (grants.Target, bool) {
	switch a.Kind {
	case OnNote, OnDoc:
		return grants.Item(a.Name), true
	case OnFolder:
		return grants.Folder(a.Name), true
	case OnArea:
		return grants.Area(a.Name), true
	case OnTable:
		return grants.Table(a.Name), true
	case OnRow:
		table, _, _ := strings.Cut(a.Name, "/")
		return grants.Table(table), true
	}
	return grants.Target{}, false
}

// Path is the note, doc or folder path an anchor lives at, "" for others.
func (a Anchor) Path() string {
	if a.Kind == OnNote || a.Kind == OnDoc || a.Kind == OnFolder {
		return a.Name
	}
	return ""
}

// FromThread rebuilds a thread's anchor. people names a principal anchor.
func FromThread(t store.Thread, people *roster.People) Anchor {
	a := Anchor{Kind: t.AnchorKind, Name: t.Anchor, From: t.LineFrom, To: t.LineTo, Version: t.Version, Quoted: t.Quoted}
	a.Label = label(a, people)
	return a
}

func label(a Anchor, people *roster.People) string {
	switch a.Kind {
	case OnBoard:
		return "the board"
	case OnFolder:
		return a.Name
	case OnArea:
		return "area " + a.Name
	case OnPrincipal:
		return "@" + people.Name(a.Name)
	case OnGroup:
		return "@" + a.Name
	case OnNote, OnDoc:
		r := refs.Ref{Sigil: '#', Name: a.Name, From: a.From, To: a.To}
		if a.From == 0 {
			r.Version = a.Version
		}
		return r.String()
	}
	return "#" + a.Name
}

// resolveSpec looks a Spec up. A refusal is returned for a name that is
// nothing, with the nearest names the caller could have seen.
func resolveSpec(ctx context.Context, tx *workspace.Tx, people *roster.People, gate *grantcheck.Gate, s Spec) (Anchor, *answer.Refusal, error) {
	switch {
	case s.board:
		return Anchor{Kind: OnBoard, Label: "the board"}, nil, nil
	case s.folder != "":
		ok, err := folderExists(ctx, tx, s.folder)
		if err != nil || !ok {
			return Anchor{}, nothing(s.folder, nil), err
		}
		return Anchor{Kind: OnFolder, Name: s.folder, Label: s.folder}, nil, nil
	}
	r := s.ref
	t, err := (&refs.Resolver{Conn: tx.Conn, Readable: gate.Readable}).Resolve(ctx, r)
	if err != nil {
		return Anchor{}, nil, err
	}
	var a Anchor
	switch t.What {
	case refs.Principal:
		a = Anchor{Kind: OnPrincipal, Name: t.Principal.ID}
	case refs.Group:
		a = Anchor{Kind: OnGroup, Name: t.Group.Name}
	case refs.Table:
		a = Anchor{Kind: OnTable, Name: t.Table}
	case refs.Row:
		a = Anchor{Kind: OnRow, Name: t.Table + "/" + t.RowID}
	case refs.Note, refs.Doc:
		var ref *answer.Refusal
		if a, ref, err = itemAnchor(ctx, tx, t, r); err != nil || ref != nil {
			return Anchor{}, ref, err
		}
	case refs.Queue, refs.Item:
		fix := answer.C("queue", "read", "queue", t.Queue.Name)
		if t.What == refs.Item {
			fix = answer.C("queue", "read", "id", strconv.FormatInt(t.Item.ID, 10))
		}
		return Anchor{}, &answer.Refusal{Code: obs.BadRequest, Fix: &fix,
			Why: t.Ref.String() + " is a queue or an item of one, which takes no comments: an item keeps its progress, result and reason, and issue op=open from=… raises one. Nothing was added."}, nil
	case refs.Issue:
		id := strconv.FormatInt(t.Issue.ID, 10)
		fix := answer.C("issue", "comment", "id", id, "body", "…")
		return Anchor{}, &answer.Refusal{Code: obs.BadRequest, Fix: &fix,
			Why: "#issues/" + id + " is an issue, which keeps its own discussion on its timeline. Nothing was added."}, nil
	default:
		if r.Sigil == '#' && r.From == 0 && r.Version == 0 {
			if ar, err := store.AreaByName(ctx, tx.Conn, r.Name); err == nil {
				a = Anchor{Kind: OnArea, Name: ar.Name}
				break
			} else if obs.CodeOf(err) != obs.NotFound {
				return Anchor{}, nil, err
			}
			if ok, err := folderExists(ctx, tx, r.Name+"/"); err != nil {
				return Anchor{}, nil, err
			} else if ok {
				a = Anchor{Kind: OnFolder, Name: r.Name + "/"}
				break
			}
		}
		return Anchor{}, nothing(r.String(), t.Nearest), nil
	}
	a.Label = label(a, people)
	return a, nil, nil
}

// itemAnchor pins an anchor on lines or a version of a note or doc to the
// version it was made at, with the lines it quotes (a doc's from its
// text), so a reader can be told later whether they changed.
func itemAnchor(ctx context.Context, tx *workspace.Tx, t refs.Target, r refs.Ref) (Anchor, *answer.Refusal, error) {
	kind, path, version := OnNote, t.Note.Path, t.Note.Version
	if t.What == refs.Doc {
		kind, path, version = OnDoc, t.Doc.Path, t.Doc.Version
	}
	a := Anchor{Kind: kind, Name: path}
	switch {
	case r.From > 0:
		n, found, err := readItem(ctx, tx.Conn, kind, path)
		if err != nil || !found {
			return a, nil, err
		}
		lines := markdown.Lines(n.text)
		if r.From > len(lines) {
			fix := answer.C("comment", "add", "on", path, "body", "…")
			return a, &answer.Refusal{Code: obs.BadRequest, Fix: &fix,
				Why: fmt.Sprintf("%s %s has %s, so it has no line %d to comment on.", upper(kind), path, answer.Lines(len(lines)), r.From)}, nil
		}
		a.From, a.To, a.Version = r.From, min(max(r.To, r.From), len(lines)), n.version
		a.Quoted = strings.Join(lines[a.From-1:a.To], "\n")
	case r.Version > 0:
		if r.Version > version {
			fix := answer.C("comment", "add", "on", fmt.Sprintf("%s v%d", path, version), "body", "…")
			return a, &answer.Refusal{Code: obs.NotFound, Fix: &fix,
				Why: fmt.Sprintf("%s %s has no version %d; it is at version %d.", upper(kind), path, r.Version, version)}, nil
		}
		a.Version = r.Version
	}
	return a, nil, nil
}

func upper(s string) string { return strings.ToUpper(s[:1]) + s[1:] }

func folderExists(ctx context.Context, tx *workspace.Tx, folder string) (bool, error) {
	areas, err := store.Areas(ctx, tx.Conn)
	if err != nil {
		return false, err
	}
	for _, ar := range areas {
		if strings.HasPrefix(ar.Folder, folder) {
			return true, nil
		}
	}
	if tx.Caller.HomeFolder() == folder {
		return true, nil
	}
	ns, err := store.NoteInfosUnder(ctx, tx.Conn, folder)
	return len(ns) > 0, err
}

func nothing(name string, nearest []string) *answer.Refusal {
	r := &answer.Refusal{Code: obs.NotFound, Why: "There is nothing to comment on at " + name + ".", Closest: nearest}
	if len(nearest) > 0 {
		fix := answer.C("comment", "add", "on", strings.TrimPrefix(nearest[0], "#"), "body", "…")
		r.Fix = &fix
	}
	return r
}

// readable reports whether the caller may see what a thread is on. Anchors
// on the board, a bot or a group are open to everyone.
func readable(tx *workspace.Tx, a Anchor) bool {
	t, ok := a.Target()
	if !ok {
		return true
	}
	return tx.May(grants.Read, t)
}

// ThreadReadable reports whether the caller may see a thread, by what it
// is on: find shows a matching comment only then.
func ThreadReadable(tx *workspace.Tx, t store.Thread) bool {
	return readable(tx, Anchor{Kind: t.AnchorKind, Name: t.Anchor})
}

// within reports whether a thread's anchor falls under a filter anchor: the
// same thing, lines of the same note, or anything under a folder or area.
func within(a, f Anchor, areaFolder, areaPrefix string) bool {
	switch f.Kind {
	case OnBoard:
		return a.Kind == OnBoard
	case OnFolder:
		p := a.Path()
		return p != "" && strings.HasPrefix(p, f.Name)
	case OnArea:
		if a.Kind == OnArea {
			return a.Name == f.Name
		}
		if p := a.Path(); p != "" {
			return areaFolder != "" && strings.HasPrefix(p, areaFolder)
		}
		if a.Kind == OnTable || a.Kind == OnRow {
			table, _, _ := strings.Cut(a.Name, "/")
			return areaPrefix != "" && strings.HasPrefix(table, areaPrefix)
		}
		return false
	case OnTable:
		table, _, _ := strings.Cut(a.Name, "/")
		return (a.Kind == OnTable || a.Kind == OnRow) && table == f.Name
	}
	return a.Kind == f.Kind && a.Name == f.Name
}
