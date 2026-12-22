package ruleop

import (
	"context"
	"fmt"
	"reflect"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/locate"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/roster"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/rules"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

const dryRunLead = "dry run: nothing was changed. Below is exactly what this call would do without dry_run=true."

func runAdd(ctx context.Context, tx *workspace.Tx, a addition) (answer.Answer, error) {
	r := a.rule
	if refusal, err := placeRefusal(ctx, tx, r.On); err != nil || refusal != nil {
		return answer.Answer{Refusal: refusal}, err
	}
	all, err := rules.InForce(ctx, tx.Conn)
	if err != nil {
		return answer.Answer{}, err
	}
	for _, x := range all {
		if x.On == r.On && x.Kind == r.Kind && reflect.DeepEqual(x.Params, r.Params) {
			fix := answer.C("library", "rule", "action", "list", "on", onArg(r.On))
			return answer.Answer{Refusal: &answer.Refusal{Code: obs.Conflict, Fix: &fix,
				Why: fmt.Sprintf("Rule %d on %s already requires %s. Nothing was changed.", x.ID, x.On, x.Requires())}}, nil
		}
	}
	areas, err := rules.Areas(ctx, tx.Conn)
	if err != nil {
		return answer.Answer{}, err
	}
	found, err := scan(ctx, tx, r, areas)
	if err != nil {
		return answer.Answer{}, err
	}
	r.MadeBy, r.MadeAt = tx.Caller.ID, tx.Now
	saved, err := rules.Insert(ctx, tx.Conn, r)
	if err != nil {
		return answer.Answer{}, err
	}
	tx.Count(obs.Counts{RowsChanged: 1})
	people, err := roster.Load(ctx, tx)
	if err != nil {
		return answer.Answer{}, err
	}
	where, err := whereOf(ctx, tx, people, found.folder)
	if err != nil {
		return answer.Answer{}, err
	}
	stated := ""
	if !a.stated {
		stated = " (written for you: pass statement to use your own words)"
	}
	undo := answer.C("library", "rule", "action", "remove", "id", fmt.Sprint(saved.ID))
	st := &answer.Status{
		Did:     fmt.Sprintf("library rule add  Rule %d on %s", saved.ID, saved.On),
		Where:   where,
		Changed: fmt.Sprintf("new Rule: %s, %s; says %q%s", saved.Kind, saved.Requires(), saved.Statement, stated),
		Undo:    &undo,
	}
	if r.On.Kind == rules.OnTable {
		st.Checked.Add("existing rows", "not checked now; every write through record op=sql or op=load that changes rows of "+r.On.Name+" is checked against it")
	} else {
		st.Checked.Add("existing notes", found.finding())
	}
	ans := answer.Answer{Status: st, Body: found.list()}
	if tx.DryRun {
		st.Did += "  · dry run: not applied"
		ans.Body = joinLines(dryRunLead, ans.Body)
	}
	ans.Next = append(ans.Next, answer.C("library", "rule", "action", "list", "on", onArg(saved.On)))
	if len(found.paths) > 0 {
		ans.Next = append(ans.Next, answer.C("note", "read", "path", found.paths[0]))
	}
	return ans, nil
}

// placeRefusal refuses a place a Rule cannot be attached to: a table or an
// area that does not exist.
func placeRefusal(ctx context.Context, tx *workspace.Tx, on rules.On) (*answer.Refusal, error) {
	switch on.Kind {
	case rules.OnTable:
		low := strings.ToLower(on.Name)
		exists, err := store.TableExists(ctx, tx.Conn, on.Name)
		if err != nil {
			return nil, err
		}
		if !exists || strings.HasPrefix(low, "v_") || strings.HasPrefix(low, "sqlite_") {
			fix := answer.C("record", "tables")
			return &answer.Refusal{Code: obs.NotFound, Fix: &fix, Why: "There is no table named " + on.Name + ". Nothing was changed."}, nil
		}
	case rules.OnArea:
		_, err := store.AreaByName(ctx, tx.Conn, on.Name)
		if obs.CodeOf(err) != obs.NotFound {
			return nil, err
		}
		fix := answer.C("look", "")
		return &answer.Refusal{Code: obs.NotFound, Fix: &fix, Why: "There is no area named " + on.Name + ". Nothing was changed."}, nil
	}
	return nil, nil
}

// whereOf is the where: line for the folder a Rule covers.
func whereOf(ctx context.Context, tx *workspace.Tx, people *roster.People, folder string) (string, error) {
	if folder == "" {
		return "", nil
	}
	pl, err := locate.Path(ctx, tx, people, folder)
	return pl.String(), err
}

// onArg is a place as the on argument writes it.
func onArg(on rules.On) string {
	if on.Kind == rules.OnFolder {
		return on.Name
	}
	return string(on.Kind) + ":" + on.Name
}

func joinLines(a, b string) string {
	switch {
	case a == "":
		return b
	case b == "":
		return a
	}
	return a + "\n" + b
}
