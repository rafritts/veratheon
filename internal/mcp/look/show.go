package look

import (
	"context"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/grantcheck"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/itempath"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/roster"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/refs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

var showOp = verb.Op{
	Name:    "show",
	Summary: "Look at the workspace, or at=<folder, note or doc path, area, table, @bot, @group or #reference>. Shows a view and the calls that go deeper, never a whole listing; a note of up to 3 KB whole.",
	Args: []verb.Arg{
		{Name: "at", Type: verb.String, Summary: "What to look at. Leave it out to see the whole workspace as you can touch it."},
		{Name: "from", Type: verb.Integer, Summary: "In a folder or group with more than fits, how many to skip."},
	},
	Unknown: unknownShow,
	Build:   buildShow,
}

func buildShow(args verb.Args) (verb.Work, error) {
	at, err := args.String("at")
	if err != nil {
		return verb.Work{}, err
	}
	at = strings.TrimSpace(at)
	from, err := args.Int("from", 0)
	if err != nil {
		return verb.Work{}, err
	}
	if from < 0 {
		return verb.Work{}, obs.E(obs.BadRequest, "argument from must be 0 or more", nil)
	}
	var ref refs.Ref
	switch {
	case at == "":
	case at[0] == '@' || at[0] == '#':
		var ok bool
		if ref, ok = refs.ParseOne(at); !ok {
			return verb.Work{}, obs.E(obs.BadRequest, "argument at is not a reference such as @sales-bot or #finance/q3-summary L21-34", nil)
		}
	case at == "/":
		at = ""
	default:
		if _, err := itempath.CleanFolder("at", at); err != nil {
			return verb.Work{}, err
		}
	}
	return verb.Work{Target: at, Run: func(ctx context.Context, tx *workspace.Tx) (answer.Answer, error) {
		v, err := newViewer(ctx, tx)
		if err != nil {
			return answer.Answer{}, err
		}
		v.from = from
		switch {
		case at == "":
			return v.workspace(ctx)
		case ref.Sigil != 0:
			return v.reference(ctx, ref)
		}
		return v.place(ctx, at, from)
	}}, nil
}

// viewer holds what every view of one call needs.
type viewer struct {
	tx     *workspace.Tx
	people *roster.People
	gate   *grantcheck.Gate
	notes  []store.NoteInfo // every live note, by path; filtered per view
	docs   []store.Doc      // every live doc, by path, without text
	from   int              // how many entries of a folder or group to skip
}

func newViewer(ctx context.Context, tx *workspace.Tx) (*viewer, error) {
	people, err := roster.Load(ctx, tx)
	if err != nil {
		return nil, err
	}
	all, err := store.NoteInfosUnder(ctx, tx.Conn, "")
	if err != nil {
		return nil, err
	}
	docs, err := store.DocsUnder(ctx, tx.Conn, "")
	if err != nil {
		return nil, err
	}
	return &viewer{tx: tx, people: people, gate: grantcheck.NewGate(tx), notes: all, docs: docs}, nil
}

// under splits the notes under folder into those the caller may read and
// a count of the rest.
func (v *viewer) under(folder string) (seen []store.NoteInfo, hidden int, err error) {
	for _, n := range v.notes {
		if !strings.HasPrefix(n.Path, folder) {
			continue
		}
		ok, err := v.gate.Readable(n.Path)
		if err != nil {
			return nil, 0, err
		}
		if ok {
			seen = append(seen, n)
		} else {
			hidden++
		}
	}
	return seen, hidden, nil
}

// place answers at= for anything that is not a reference: a folder, an
// area or a table by name, a note or doc path, or a folder written
// without its slash.
func (v *viewer) place(ctx context.Context, at string, from int) (answer.Answer, error) {
	if strings.HasSuffix(at, "/") {
		f, _ := itempath.CleanFolder("at", at)
		return v.folder(ctx, f, from)
	}
	if _, ok := refs.IssueNumber(at); ok {
		return v.reference(ctx, refs.Ref{Sigil: '#', Name: at})
	}
	path, err := itempath.Clean("at", at)
	if err != nil {
		// An old path may be any file name at all ("ops/Q3 notes.md").
		if a, ok, ferr := v.former(ctx, strings.TrimSpace(at)); ferr != nil || ok {
			return a, ferr
		}
		return answer.Answer{}, err
	}
	if !strings.Contains(path, "/") {
		if a, err := store.AreaByName(ctx, v.tx.Conn, path); err == nil {
			return v.folder(ctx, a.Folder, from)
		} else if obs.CodeOf(err) != obs.NotFound {
			return answer.Answer{}, err
		}
		if ok, err := store.TableExists(ctx, v.tx.Conn, path); err != nil {
			return answer.Answer{}, err
		} else if ok {
			return v.table(ctx, path)
		}
	}
	for _, n := range v.notes {
		if n.Path == path {
			return v.item(ctx, n, refs.Ref{})
		}
	}
	if a, found, err := v.doc(ctx, path, refs.Ref{}); err != nil || found {
		return a, err
	}
	for _, n := range v.notes {
		if strings.HasPrefix(n.Path, path+"/") {
			return v.folder(ctx, path+"/", from)
		}
	}
	for _, d := range v.docs {
		if strings.HasPrefix(d.Path, path+"/") {
			return v.folder(ctx, path+"/", from)
		}
	}
	if home := v.tx.Caller.HomeFolder(); home == path+"/" {
		return v.folder(ctx, home, from)
	}
	if !strings.Contains(path, "/") {
		if a, ok, err := v.pointer(ctx, path); err != nil || ok {
			return a, err
		}
	}
	if a, ok, err := v.former(ctx, path); err != nil || ok {
		return a, err
	}
	return v.nothingAt(ctx, path)
}

// nothingAt refuses a name that is nothing, offering the closest names the
// caller could have seen: readable notes, their folders, and areas.
func (v *viewer) nothingAt(ctx context.Context, path string) (answer.Answer, error) {
	seen, _, err := v.under("")
	if err != nil {
		return answer.Answer{}, err
	}
	names := map[string]bool{}
	for _, n := range seen {
		names[n.Path] = true
		for _, f := range store.Ancestors(n.Path) {
			names[f] = true
		}
	}
	areas, err := store.Areas(ctx, v.tx.Conn)
	if err != nil {
		return answer.Answer{}, err
	}
	for _, a := range areas {
		names[a.Folder] = true
	}
	var cands []string
	for n := range names {
		cands = append(cands, n)
	}
	closest := refs.Nearest(path, cands, 3)
	if len(closest) == 0 {
		closest = refs.Nearest(path+"/", cands, 3)
	}
	r := &answer.Refusal{Code: obs.NotFound, Why: "There is nothing at " + path + ".", Closest: closest}
	if len(closest) > 0 {
		fix := answer.C("look", "", "at", closest[0])
		r.Fix = &fix
	}
	return answer.Answer{Refusal: r, Next: []answer.Call{answer.FindFor(path), answer.C("look", "")}}, nil
}
