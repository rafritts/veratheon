package source

import (
	"context"
	"fmt"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/grants"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/grantcheck"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/roster"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/refs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

var unpointOp = verb.Op{
	Name:    "unpoint",
	Summary: "Take a pointer off the map. Lineage that names it keeps saying what it was. Needs write on its area.",
	Mutates: true,
	Args: []verb.Arg{
		{Name: "name", Type: verb.String, Required: true, Summary: "The pointer's name."},
	},
	Build: buildUnpoint,
}

func buildUnpoint(args verb.Args) (verb.Work, error) {
	name, err := args.Need("name")
	if err != nil {
		return verb.Work{}, err
	}
	name = strings.TrimSpace(name)
	return verb.Work{Target: name, Run: func(ctx context.Context, tx *workspace.Tx) (answer.Answer, error) {
		return runUnpoint(ctx, tx, name)
	}}, nil
}

func runUnpoint(ctx context.Context, tx *workspace.Tx, name string) (answer.Answer, error) {
	people, err := roster.Load(ctx, tx)
	if err != nil {
		return answer.Answer{}, err
	}
	p, err := store.PointerByName(ctx, tx.Conn, name)
	if obs.CodeOf(err) == obs.NotFound {
		names, err := store.PointerNames(ctx, tx.Conn)
		if err != nil {
			return answer.Answer{}, err
		}
		closest := nearestNames(name, names)
		r := &answer.Refusal{Code: obs.NotFound, Why: "There is no pointer called " + name + ".", Closest: closest}
		if len(closest) > 0 {
			fix := answer.C("source", "unpoint", "name", closest[0])
			r.Fix = &fix
		}
		return answer.Answer{Refusal: r}, nil
	}
	if err != nil {
		return answer.Answer{}, err
	}
	if r, err := grantcheck.Allow(ctx, tx, people, grants.Write, grants.Area(p.Area)); err != nil || r != nil {
		return answer.Answer{Refusal: r}, err
	}
	if err := store.RemovePointer(ctx, tx.Conn, p.ID); err != nil {
		return answer.Answer{}, err
	}
	tx.Count(obs.Counts{RowsChanged: 1})
	_, uses, err := store.LinksTo(ctx, tx.Conn, "pointer", fmt.Sprint(p.ID), 0)
	if err != nil {
		return answer.Answer{}, err
	}
	at, err := areaWhere(ctx, tx, people, p.Area)
	if err != nil {
		return answer.Answer{}, err
	}
	var checks answer.Checks
	if uses == 0 {
		checks.Add("lineage", "nothing names it as a source")
	} else {
		checks.Add("lineage", answer.Count(uses, "item")+" name it as a source; they keep it, shown as unpointed")
	}
	pairs := []string{"name", p.Name, "system", p.System, "address", p.Address, "area", p.Area}
	if p.Description != "" {
		pairs = append(pairs, "description", p.Description)
	}
	undo := answer.C("source", "point", pairs...)
	st := &answer.Status{
		Did:     "source unpoint  " + p.Name,
		Where:   at,
		Changed: fmt.Sprintf("pointer removed · was %s · %s, made by %s %s", p.System, answer.Clip(p.Address, 60), people.Who(tx, p.MadeBy), answer.Ago(tx.Now, p.MadeAt)),
		Checked: checks,
		Undo:    &undo,
	}
	ans := answer.Answer{Status: st, Next: []answer.Call{answer.LookAt("")}}
	if tx.DryRun {
		st.Did += "  · dry run: not applied"
		ans.Body = "dry run: nothing was changed. Below is exactly what this call would do without dry_run=true."
	}
	return ans, nil
}

// nearestNames is up to three names close to name.
func nearestNames(name string, names []string) []string {
	return refs.Nearest(name, names, 3)
}
