package source

import (
	"context"
	"fmt"
	"strings"
	"unicode"

	"github.com/rafritts/veratheon-tyrant/internal/grants"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/grantcheck"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/roster"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// Bounds on a pointer's fields.
const (
	maxPointerName = 60
	maxPointerText = 500
)

var pointOp = verb.Op{
	Name:    "point",
	Summary: "Put a thing that lives elsewhere on the map: a pull request, an email, a ticket. Veratheon never fetches it. Needs write on the area.",
	Mutates: true,
	Args: []verb.Arg{
		{Name: "name", Type: verb.String, Required: true, Summary: "Its name, such as pr-1042: a letter, then letters, digits, -, _ or ., at most 60."},
		{Name: "system", Type: verb.String, Required: true, Summary: "Where it lives: github, gmail. One line, at most 500 bytes.", Example: "github"},
		{Name: "address", Type: verb.String, Required: true, Summary: "How to find it there, as that system names it: a URL, a file path, a ticket number. Kept as written and never fetched or checked. One line, at most 500 bytes.", Example: "https://github.com/acme/site"},
		{Name: "area", Type: verb.String, Required: true, Summary: "Its area.", Example: "general"},
		{Name: "description", Type: verb.String, Summary: "One sentence, at most 500 bytes."},
	},
	Build: buildPoint,
}

func buildPoint(args verb.Args) (verb.Work, error) {
	var p store.Pointer
	var err error
	if p.Name, err = args.Need("name"); err != nil {
		return verb.Work{}, err
	}
	p.Name = strings.TrimSpace(p.Name)
	if !pointerName(p.Name) {
		return verb.Work{}, obs.Ef(obs.BadRequest, nil, "argument name must be a letter then letters, digits, -, _ or ., at most %d", maxPointerName)
	}
	for _, f := range []struct {
		arg string
		to  *string
	}{{"system", &p.System}, {"address", &p.Address}, {"area", &p.Area}} {
		if *f.to, err = args.Need(f.arg); err != nil {
			return verb.Work{}, err
		}
		*f.to = strings.TrimSpace(*f.to)
	}
	if p.Description, err = args.String("description"); err != nil {
		return verb.Work{}, err
	}
	p.Description = strings.TrimSpace(p.Description)
	for _, f := range []struct{ arg, v string }{{"system", p.System}, {"address", p.Address}, {"description", p.Description}} {
		if len(f.v) > maxPointerText || strings.ContainsRune(f.v, '\n') {
			return verb.Work{}, obs.Ef(obs.BadRequest, nil, "argument %s must be one line of at most %d bytes", f.arg, maxPointerText)
		}
	}
	return verb.Work{Target: p.Name, Run: func(ctx context.Context, tx *workspace.Tx) (answer.Answer, error) {
		return runPoint(ctx, tx, p)
	}}, nil
}

func pointerName(s string) bool {
	if s == "" || len(s) > maxPointerName {
		return false
	}
	for i, r := range s {
		ok := unicode.IsLetter(r) || (i > 0 && (unicode.IsDigit(r) || strings.ContainsRune("-_.", r)))
		if !ok {
			return false
		}
	}
	return true
}

func runPoint(ctx context.Context, tx *workspace.Tx, p store.Pointer) (answer.Answer, error) {
	people, err := roster.Load(ctx, tx)
	if err != nil {
		return answer.Answer{}, err
	}
	a, err := store.AreaByName(ctx, tx.Conn, p.Area)
	if obs.CodeOf(err) == obs.NotFound || (err == nil && a.Archived) {
		return noArea(ctx, tx, p)
	}
	if err != nil {
		return answer.Answer{}, err
	}
	if r, err := grantcheck.Allow(ctx, tx, people, grants.Write, grants.Area(p.Area)); err != nil || r != nil {
		return answer.Answer{Refusal: r}, err
	}
	if clash, err := nameTaken(ctx, tx, people, p.Name); err != nil || clash != nil {
		return deref(clash), err
	}
	p.MadeBy, p.MadeAt = tx.Caller.ID, tx.Now
	changed := fmt.Sprintf("new pointer · %s · %s", p.System, answer.Clip(p.Address, 80))
	revived, err := store.RevivePointer(ctx, tx.Conn, p)
	if err != nil {
		return answer.Answer{}, err
	}
	if revived {
		changed = fmt.Sprintf("pointer brought back · %s · %s; lineage that named it names it again", p.System, answer.Clip(p.Address, 80))
	} else if _, err := store.InsertPointer(ctx, tx.Conn, p); err != nil {
		return answer.Answer{}, err
	}
	tx.Count(obs.Counts{RowsChanged: 1})
	at, err := areaWhere(ctx, tx, people, p.Area)
	if err != nil {
		return answer.Answer{}, err
	}
	var checks answer.Checks
	checks.Add("name", "free; use it in sources as "+p.Name)
	checks.Add("fetched", "never: Veratheon records where it is, not what it says")
	undo := answer.C("source", "unpoint", "name", p.Name)
	st := &answer.Status{
		Did:     "source point  " + p.Name,
		Where:   at,
		Changed: changed,
		Checked: checks,
		Undo:    &undo,
	}
	ans := answer.Answer{Status: st, Next: []answer.Call{
		answer.C("source", "declare", "item", "…", "sources", p.Name),
		answer.C("source", "trace", "item", p.Name),
	}}
	if tx.DryRun {
		st.Did += "  · dry run: not applied"
		ans.Body = "dry run: nothing was changed. Below is exactly what this call would do without dry_run=true."
	}
	return ans, nil
}

// nameTaken refuses a pointer name another live pointer holds, or that a
// table holds, because a bare name in sources finds the table first.
func nameTaken(ctx context.Context, tx *workspace.Tx, people *roster.People, name string) (*answer.Answer, error) {
	if other, err := store.PointerByName(ctx, tx.Conn, name); err == nil {
		fix := answer.C("source", "trace", "item", other.Name)
		return &answer.Answer{Refusal: &answer.Refusal{Code: obs.Conflict, Fix: &fix, Why: fmt.Sprintf(
			"A pointer called %s already exists (%s · %s, made by %s %s). Nothing was changed; choose another name.",
			other.Name, other.System, answer.Clip(other.Address, 60), people.Who(tx, other.MadeBy), answer.Ago(tx.Now, other.MadeAt))}}, nil
	} else if obs.CodeOf(err) != obs.NotFound {
		return nil, err
	}
	if ok, err := store.TableExists(ctx, tx.Conn, name); err != nil || !ok {
		return nil, err
	}
	return &answer.Answer{Refusal: &answer.Refusal{Code: obs.Conflict,
		Why: "A table is called " + name + ", and a name in sources finds the table first. Nothing was changed; choose another name."}}, nil
}

// noArea refuses a pointer for an area that does not exist, offering the
// closest area by name.
func noArea(ctx context.Context, tx *workspace.Tx, p store.Pointer) (answer.Answer, error) {
	areas, err := store.Areas(ctx, tx.Conn)
	if err != nil {
		return answer.Answer{}, err
	}
	var names []string
	for _, a := range areas {
		if !a.Archived {
			names = append(names, a.Name)
		}
	}
	closest := nearestNames(p.Area, names)
	r := &answer.Refusal{Code: obs.NotFound, Why: "There is no area called " + p.Area + ".", Closest: closest}
	if len(closest) > 0 {
		fix := answer.C("source", "point", "name", p.Name, "system", p.System, "address", p.Address, "area", closest[0])
		r.Fix = &fix
	}
	return answer.Answer{Refusal: r, Next: []answer.Call{answer.LookAt("")}}, nil
}
