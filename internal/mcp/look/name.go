package look

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/grants"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/grantcheck"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/locate"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/roster"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/refs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

var nameOp = verb.Op{
	Name:    "name",
	Summary: "Give a name to what you found (a note or doc, lines or a version of it, a table, a row), so you and others can write #name anywhere a reference goes.",
	Mutates: true,
	Args: []verb.Arg{
		{Name: "handle", Type: verb.String, Required: true, Summary: "A name such as q3_figures: a letter, then letters, digits, - and _, at most 40."},
		{Name: "at", Type: verb.String, Required: true, Summary: "What it names, as a reference: #finance/q3-summary L21-34, #finance/q3-summary v6, #finance/q3.pdf, #leads or #leads/42."},
	},
	Build: buildName,
}

func buildName(args verb.Args) (verb.Work, error) {
	name, err := args.Need("handle")
	if err != nil {
		return verb.Work{}, err
	}
	name = strings.TrimPrefix(strings.TrimSpace(name), "#")
	if !refs.IsHandleName(name) {
		return verb.Work{}, obs.Ef(obs.BadRequest, nil, "argument handle must be a letter, then letters, digits, - and _, at most %d", refs.MaxHandleName)
	}
	at, err := args.Need("at")
	if err != nil {
		return verb.Work{}, err
	}
	at = strings.TrimSpace(at)
	if !strings.HasPrefix(at, "#") {
		at = "#" + at
	}
	r, ok := refs.ParseOne(at)
	if !ok {
		return verb.Work{}, obs.E(obs.BadRequest, "argument at must be one reference, such as #finance/q3-summary L21-34 or #leads/42", nil)
	}
	return verb.Work{Target: "#" + name, Run: func(ctx context.Context, tx *workspace.Tx) (answer.Answer, error) {
		return runName(ctx, tx, name, r)
	}}, nil
}

func runName(ctx context.Context, tx *workspace.Tx, name string, r refs.Ref) (answer.Answer, error) {
	people, err := roster.Load(ctx, tx)
	if err != nil {
		return answer.Answer{}, err
	}
	gate := grantcheck.NewGate(tx)
	if refused, err := shadows(ctx, tx, people, name); err != nil || refused != nil {
		return deref(refused), err
	}
	t, err := (&refs.Resolver{Conn: tx.Conn, Readable: gate.Readable}).Resolve(ctx, r)
	if err != nil {
		return answer.Answer{}, err
	}
	h := store.Handle{Name: name, MadeBy: tx.Caller.ID, MadeAt: tx.Now}
	var target grants.Target
	var what, where string
	switch {
	case t.Handle != nil:
		fix := answer.C("look", "name", "handle", name, "at", t.Named.String())
		return answer.Answer{Refusal: &answer.Refusal{Code: obs.BadRequest, Fix: &fix,
			Why: r.String() + " is itself a handle. Name the thing it names instead, so one name never hangs on another."}}, nil
	case r.VersionTo > 0:
		fix := answer.C("look", "name", "handle", name, "at", refs.Ref{Sigil: '#', Name: r.Name, Version: r.VersionTo}.String())
		return answer.Answer{Refusal: &answer.Refusal{Code: obs.BadRequest, Fix: &fix,
			Why: "A handle names one version, not a change between two. Name the later version, or pass " + r.String() + " itself."}}, nil
	case t.What == refs.Doc:
		h.Kind, h.Target, h.LineFrom, h.LineTo, h.Version = "doc", strconv.FormatInt(t.Doc.ID, 10), r.From, r.To, r.Version
		target = grants.Item(t.Doc.Path)
		what = docWhat(r, t.Doc.Path)
		pl, err := locate.Path(ctx, tx, people, t.Doc.Path)
		if err != nil {
			return answer.Answer{}, err
		}
		where = pl.String()
	case t.What == refs.Note:
		h.Kind, h.Target, h.LineFrom, h.LineTo, h.Version = "note", strconv.FormatInt(t.Note.ID, 10), r.From, r.To, r.Version
		target = grants.Item(t.Note.Path)
		what = noteWhat(r, t.Note)
		pl, err := locate.Path(ctx, tx, people, t.Note.Path)
		if err != nil {
			return answer.Answer{}, err
		}
		where = pl.String()
	case t.What == refs.Table || t.What == refs.Row:
		h.Kind, h.Target, h.RowID = "table", t.Table, t.RowID
		what = "table " + t.Table
		if t.What == refs.Row {
			h.Kind, what = "row", fmt.Sprintf("the row of table %s whose id is %s", t.Table, t.RowID)
		}
		target = grants.Table(t.Table)
		where = "table " + t.Table
	case t.What == refs.Principal || t.What == refs.Group:
		return answer.Answer{Refusal: &answer.Refusal{Code: obs.BadRequest,
			Why: "A handle names data: a note or doc, lines or a version of it, a table or a row. A bot or a group already has its name."}}, nil
	default:
		ref := &answer.Refusal{Code: obs.NotFound, Why: r.String() + " names nothing in this workspace, so there is nothing to name.", Closest: t.Nearest}
		if len(t.Nearest) > 0 {
			fix := answer.C("look", "name", "handle", name, "at", t.Nearest[0])
			ref.Fix = &fix
		}
		return answer.Answer{Refusal: ref}, nil
	}
	if refusal, err := grantcheck.Allow(ctx, tx, people, grants.Read, target); err != nil || refusal != nil {
		return answer.Answer{Refusal: refusal}, err
	}
	if err := store.InsertHandle(ctx, tx.Conn, h); err != nil {
		return answer.Answer{}, err
	}
	tx.Count(obs.Counts{RowsChanged: 1})
	var checks answer.Checks
	checks.Add("shadowing", "no note or table is called "+name)
	checks.Add("Grants", "anyone who may read "+what+" can use #"+name)
	undo := answer.C("look", "unname", "handle", name)
	st := &answer.Status{
		Did:     "look name  #" + name,
		Where:   where + " · handle kept by you",
		Changed: "#" + name + " now names " + what,
		Checked: checks,
		Undo:    &undo,
	}
	a := answer.Answer{Status: st, Next: []answer.Call{answer.C("look", "resolve", "ref", "#"+name), answer.LookAt("#" + name)}}
	if tx.DryRun {
		st.Did += "  · dry run: not applied"
		a.Body = "dry run: nothing was changed. Below is exactly what this call would do without dry_run=true."
	}
	return a, nil
}

// shadows refuses a name a handle already has, or that a note or table
// has, because #name must keep meaning the real thing.
func shadows(ctx context.Context, tx *workspace.Tx, people *roster.People, name string) (*answer.Answer, error) {
	if h, err := store.HandleByName(ctx, tx.Conn, name); err == nil {
		fix := answer.C("look", "resolve", "ref", "#"+h.Name)
		return &answer.Answer{Refusal: &answer.Refusal{Code: obs.Conflict, Fix: &fix, Why: fmt.Sprintf(
			"#%s is already a handle, made by %s %s. Nothing was changed; choose another name.", h.Name, people.Who(tx, h.MadeBy), answer.Ago(tx.Now, h.MadeAt))}}, nil
	} else if obs.CodeOf(err) != obs.NotFound {
		return nil, err
	}
	what := ""
	if _, err := store.NoteInfoByPath(ctx, tx.Conn, name); err == nil {
		what = "a note"
	} else if obs.CodeOf(err) != obs.NotFound {
		return nil, err
	}
	if _, err := store.DocInfoByPath(ctx, tx.Conn, name); err == nil {
		what = "a doc"
	} else if obs.CodeOf(err) != obs.NotFound {
		return nil, err
	}
	if ok, err := store.TableExists(ctx, tx.Conn, name); err != nil {
		return nil, err
	} else if ok {
		what = "a table"
	}
	if what == "" {
		return nil, nil
	}
	return &answer.Answer{Refusal: &answer.Refusal{Code: obs.Conflict, Why: fmt.Sprintf(
		"%s is called %s, and a handle of that name would hide it. Nothing was changed; choose another name.", capital(what), name)}}, nil
}

// noteWhat is what a handle to a note names, in words.
func noteWhat(r refs.Ref, n store.NoteInfo) string {
	switch {
	case r.From > 0:
		return fmt.Sprintf("lines %d–%d of note %s", r.From, max(r.From, r.To), n.Path)
	case r.Version > 0:
		return fmt.Sprintf("version %d of note %s", r.Version, n.Path)
	}
	return "note " + n.Path
}

// docWhat is what a handle to a doc names, in words.
func docWhat(r refs.Ref, path string) string {
	switch {
	case r.From > 0:
		return fmt.Sprintf("lines %d–%d of the text of doc %s", r.From, max(r.From, r.To), path)
	case r.Version > 0:
		return fmt.Sprintf("version %d of doc %s", r.Version, path)
	}
	return "doc " + path
}

func capital(s string) string { return strings.ToUpper(s[:1]) + s[1:] }

func deref(a *answer.Answer) answer.Answer {
	if a == nil {
		return answer.Answer{}
	}
	return *a
}
