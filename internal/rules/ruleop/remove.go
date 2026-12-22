package ruleop

import (
	"context"
	"fmt"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/roster"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/rules"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// runRemove takes a Rule out of force. It stays readable, so declarations
// that name it still make sense.
func runRemove(ctx context.Context, tx *workspace.Tx, id int64) (answer.Answer, error) {
	r, err := rules.ByID(ctx, tx.Conn, id)
	if obs.CodeOf(err) == obs.NotFound || (err == nil && !r.InForce()) {
		fix := answer.C("library", "rule", "action", "list")
		return answer.Answer{Refusal: &answer.Refusal{Code: obs.NotFound, Fix: &fix,
			Why: fmt.Sprintf("There is no Rule %d in force. Nothing was changed.", id)}}, nil
	}
	if err != nil {
		return answer.Answer{}, err
	}
	// The adders Rule belongs to its queue: it is made with queue op=create
	// or op=change adders=[…], so it is lifted there too, as adding one
	// here is refused.
	if r.Kind == rules.Adders {
		name := strings.TrimSuffix(strings.TrimPrefix(r.On.Name, "queues/"), "/")
		fix := answer.C("queue", "change", "queue", name, "adders", "[]")
		return answer.Answer{Refusal: &answer.Refusal{Code: obs.BadRequest, Fix: &fix,
			Why: fmt.Sprintf("Rule %d is queue %s's adders Rule: it is lifted with queue op=change queue=%s adders=[], as it is made there. Nothing was changed.", r.ID, name, name)}}, nil
	}
	if err := rules.Remove(ctx, tx.Conn, id, tx.Caller.ID, tx.Now); err != nil {
		return answer.Answer{}, err
	}
	tx.Count(obs.Counts{RowsChanged: 1})
	people, err := roster.Load(ctx, tx)
	if err != nil {
		return answer.Answer{}, err
	}
	areas, err := rules.Areas(ctx, tx.Conn)
	if err != nil {
		return answer.Answer{}, err
	}
	where, err := whereOf(ctx, tx, people, folderOf(r.On, areas))
	if err != nil {
		return answer.Answer{}, err
	}
	pairs := []string{"action", "add", "on", onArg(r.On), "kind", string(r.Kind)}
	pairs = append(pairs, paramArgs(r.Kind, r.Params)...)
	pairs = append(pairs, "statement", r.Statement)
	undo := answer.C("library", "rule", pairs...)
	st := &answer.Status{
		Did:     fmt.Sprintf("library rule remove  Rule %d on %s", r.ID, r.On),
		Where:   where,
		Changed: fmt.Sprintf("Rule %d (%s, %s; set by %s %s) is no longer in force; it stays on record", r.ID, r.Kind, r.Requires(), people.Who(tx, r.MadeBy), answer.Ago(tx.Now, r.MadeAt)),
		Undo:    &undo,
	}
	st.Checked.Add("stored items", "nothing changes for them; writes there are no longer checked against this Rule")
	a := answer.Answer{Status: st}
	if tx.DryRun {
		st.Did += "  · dry run: not applied"
		a.Body = dryRunLead
	}
	a.Next = append(a.Next, answer.C("library", "rule", "action", "list", "on", onArg(r.On)))
	return a, nil
}
