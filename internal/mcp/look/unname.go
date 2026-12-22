package look

import (
	"context"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/grantcheck"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/roster"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/refs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

var unnameOp = verb.Op{
	Name:    "unname",
	Summary: "Remove a handle. Its maker, the librarian, the Chief of Staff or the human may. Notes that use it then name nothing there.",
	Mutates: true,
	Args: []verb.Arg{
		{Name: "handle", Type: verb.String, Required: true, Summary: "The handle, such as q3_figures."},
	},
	Build: buildUnname,
}

func buildUnname(args verb.Args) (verb.Work, error) {
	name, err := args.Need("handle")
	if err != nil {
		return verb.Work{}, err
	}
	name = strings.TrimPrefix(strings.TrimSpace(name), "#")
	return verb.Work{Target: "#" + name, Run: func(ctx context.Context, tx *workspace.Tx) (answer.Answer, error) {
		return runUnname(ctx, tx, name)
	}}, nil
}

func runUnname(ctx context.Context, tx *workspace.Tx, name string) (answer.Answer, error) {
	people, err := roster.Load(ctx, tx)
	if err != nil {
		return answer.Answer{}, err
	}
	gate := grantcheck.NewGate(tx)
	r := refs.Ref{Sigil: '#', Name: name, Line: 1}
	h, err := store.HandleByName(ctx, tx.Conn, name)
	if obs.CodeOf(err) == obs.NotFound {
		names, err := store.HandleNames(ctx, tx.Conn)
		if err != nil {
			return answer.Answer{}, err
		}
		closest := refs.Nearest(name, names, 3)
		ref := &answer.Refusal{Code: obs.NotFound, Why: "There is no handle #" + name + ".", Closest: closest}
		if len(closest) > 0 {
			fix := answer.C("look", "unname", "handle", closest[0])
			ref.Fix = &fix
		}
		return answer.Answer{Refusal: ref}, nil
	}
	if err != nil {
		return answer.Answer{}, err
	}
	if h.MadeBy != tx.Caller.ID {
		switch tx.Caller.Rank {
		case store.RankLibrarian, store.RankChiefOfStaff, store.RankHuman:
			tx.MarkOverride()
		default:
			return answer.Answer{Refusal: &answer.Refusal{Code: obs.NoManageGrant, Custodian: people.Name(h.MadeBy),
				Why: "Only the maker of #" + h.Name + ", " + people.Name(h.MadeBy) + ", or the librarian may remove it. Nothing was changed.",
				Ask: "ask " + people.Name(h.MadeBy) + " to remove it, or make a handle of your own under another name"}}, nil
		}
	}
	t, err := (&refs.Resolver{Conn: tx.Conn, Readable: gate.Readable}).Resolve(ctx, r)
	if err != nil {
		return answer.Answer{}, err
	}
	if err := store.DeleteHandle(ctx, tx.Conn, h.Name); err != nil {
		return answer.Answer{}, err
	}
	tx.Count(obs.Counts{RowsChanged: 1})
	users, err := store.HandleUsers(ctx, tx.Conn, h.Name)
	if err != nil {
		return answer.Answer{}, err
	}
	var checks answer.Checks
	switch users {
	case 0:
		checks.Add("references", "no note uses #"+h.Name)
	case 1:
		checks.Add("references", "1 note uses #"+h.Name+"; it now names nothing there")
	default:
		checks.Add("references", answer.Count(users, "note")+" use #"+h.Name+"; it now names nothing there")
	}
	st := &answer.Status{
		Did:     "look unname  #" + h.Name,
		Where:   "handle made by " + people.Who(tx, h.MadeBy) + " " + answer.Ago(tx.Now, h.MadeAt),
		Changed: "#" + h.Name + " is gone",
		Checked: checks,
		NoUndo:  "none: what it named is gone, so it cannot be named again",
	}
	if t.What != refs.Missing {
		st.Changed += "; it named " + t.Named.String()
		undo := answer.C("look", "name", "handle", h.Name, "at", t.Named.String())
		st.Undo = &undo
	}
	a := answer.Answer{Status: st, Next: []answer.Call{answer.LookAt("")}}
	if tx.DryRun {
		st.Did += "  · dry run: not applied"
		a.Body = "dry run: nothing was changed. Below is exactly what this call would do without dry_run=true."
	}
	return a, nil
}
