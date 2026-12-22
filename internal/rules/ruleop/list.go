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

const maxListed = 50

// runList shows the Rules in force: all of them, or those that apply to
// what is filed at a place (attached there, above it, or to its area).
func runList(ctx context.Context, tx *workspace.Tx, on rules.On) (answer.Answer, error) {
	all, err := rules.InForce(ctx, tx.Conn)
	if err != nil {
		return answer.Answer{}, err
	}
	areas, err := rules.Areas(ctx, tx.Conn)
	if err != nil {
		return answer.Answer{}, err
	}
	people, err := roster.Load(ctx, tx)
	if err != nil {
		return answer.Answer{}, err
	}
	shown := all
	scope := "in this workspace"
	if on.Name != "" {
		folder := folderOf(on, areas)
		shown = nil
		for _, r := range all {
			if r.On == on || (folder != "" && rules.Applies(r, folder+"x", areas)) {
				shown = append(shown, r)
			}
		}
		scope = "that apply to " + on.String()
	}
	var b strings.Builder
	switch len(shown) {
	case 0:
		fmt.Fprintf(&b, "no Rules %s", scope)
	default:
		fmt.Fprintf(&b, "Rules %s: %d", scope, len(shown))
	}
	for i, r := range shown {
		if i == maxListed {
			fmt.Fprintf(&b, "\n  … %d more", len(shown)-maxListed)
			break
		}
		fmt.Fprintf(&b, "\n  Rule %d · on %s · %s: %s · %q · set by %s %s",
			r.ID, r.On, r.Kind, r.Requires(), r.Statement, people.Who(tx, r.MadeBy), answer.Ago(tx.Now, r.MadeAt))
	}
	tx.Count(obs.Counts{RowsReturned: int64(min(len(shown), maxListed))})
	a := answer.Answer{Body: b.String()}
	if len(shown) > 0 {
		a.Next = append(a.Next, answer.C("library", "rule", "action", "remove", "id", fmt.Sprint(shown[0].ID), "dry_run", "true"))
	}
	return a, nil
}
