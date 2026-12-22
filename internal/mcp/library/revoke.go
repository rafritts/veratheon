package library

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/grants"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// usageWindow is how far back a revoke looks at what the losers did.
const usageWindow = 30 * 24 * time.Hour

var revokeOp = verb.Op{
	Name:    "revoke",
	Summary: "Remove a Grant, named exactly as it was made. Says who loses what and how often each used it in the last 30 days.",
	Args:    grantArgList,
	Mutates: true,
	Rank:    rank,
	Build: func(args verb.Args) (verb.Work, error) {
		g, err := readGrantArgs(args)
		if err != nil {
			return verb.Work{}, err
		}
		return verb.Work{Target: g.on.String(), Run: func(ctx context.Context, tx *workspace.Tx) (answer.Answer, error) {
			return revoke(ctx, tx, g)
		}}, nil
	},
}

func revoke(ctx context.Context, tx *workspace.Tx, g grantArgs) (answer.Answer, error) {
	w, ref, err := findWho(ctx, tx, g.who, true)
	if err != nil || ref != nil {
		return answer.Answer{Refusal: ref}, err
	}
	on := g.on
	if on.Kind == "" {
		// A bare name: whatever kind the Grant to w was made on.
		for _, k := range []string{"area", "table"} {
			if ok, err := store.HasGrant(ctx, tx.Conn, w.grant(g.level.String(), k, on.Name)); err != nil {
				return answer.Answer{}, err
			} else if ok {
				on.Kind = k
				break
			}
		}
	}
	row := w.grant(g.level.String(), on.Kind, on.Name)
	before, err := holdings(ctx, tx, on.Target())
	if err != nil {
		return answer.Answer{}, err
	}
	removed, err := store.DeleteGrant(ctx, tx.Conn, row)
	if err != nil {
		return answer.Answer{}, err
	}
	if !removed {
		fix := answer.C("library", "view", "who", w.Ref())
		return answer.Answer{Refusal: &answer.Refusal{Code: obs.NotFound,
			Why: fmt.Sprintf("There is no Grant of %s on %s to %s. Revoke names a Grant exactly as it was made.", g.level, on, w), Fix: &fix}}, nil
	}
	if err := recordStructure(ctx, tx, store.StructGrant, grantTarget(w, on.String()), g.level.String(), ""); err != nil {
		return answer.Answer{}, err
	}
	after, err := holdings(ctx, tx, on.Target())
	if err != nil {
		return answer.Answer{}, err
	}
	reach, err := members(ctx, tx, w)
	if err != nil {
		return answer.Answer{}, err
	}
	where, err := whereOf(ctx, tx, on)
	if err != nil {
		return answer.Answer{}, err
	}
	lost := shifts(before, after)
	used, err := usage(ctx, tx, lost, on)
	if err != nil {
		return answer.Answer{}, err
	}

	var checks answer.Checks
	checks.Add("reached", bots(len(reach)))
	checks.Add(g.level.String()+" or more on "+on.String(), fmt.Sprintf("%s before, %s after", bots(atLeast(before, g.level)), bots(atLeast(after, g.level))))
	checks.Add("other Grants", fmt.Sprintf("%s still hold what they had through other Grants or custody", bots(len(reach)-len(lost))))
	changed := "nobody loses anything: everyone it reached holds as much through other Grants or custody"
	if len(lost) > 0 {
		changed = fmt.Sprintf("%s lose%s: %s · used it in the last 30 days: %s", bots(len(lost)), plural1(len(lost)), listShifts(lost), used)
	}
	undo := grantCall("grant", w, g.level, on)
	st := &answer.Status{
		Did:     fmt.Sprintf("library revoke  %s on %s from %s", g.level, on, w),
		Where:   where,
		Changed: changed,
		Checked: checks,
		Undo:    &undo,
	}
	return finish(tx, st, "", answer.C("library", "view", "on", on.String())), nil
}

// usage says how many calls each loser made on the target in the last 30
// days, from the audit trail.
func usage(ctx context.Context, tx *workspace.Tx, lost []shift, on grants.On) (string, error) {
	if len(lost) == 0 {
		return "", nil
	}
	folder, names := on.Name, []string(nil)
	switch on.Kind {
	case "table":
		folder, names = "", []string{on.Name}
	case "area":
		a, err := store.AreaByName(ctx, tx.Conn, on.Name)
		if err != nil {
			return "", err
		}
		folder = a.Folder
	}
	var parts []string
	for i, s := range lost {
		if i == MaxList {
			parts = append(parts, fmt.Sprintf("and %d more", len(lost)-MaxList))
			break
		}
		p, err := store.PrincipalByName(ctx, tx.Conn, s.name)
		if err != nil {
			return "", err
		}
		n, err := store.CallsOn(ctx, tx.Conn, p.ID, tx.Now.Add(-usageWindow), folder, names)
		if err != nil {
			return "", err
		}
		parts = append(parts, fmt.Sprintf("%s %d call%s", s.name, n, plural(n)))
	}
	return strings.Join(parts, ", "), nil
}

func plural(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}
