package library

import (
	"context"
	"fmt"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/grants"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// What join and leave share: who, which group, and what the group's Grants
// mean for that one bot.

var memberArgs = []verb.Arg{
	{Name: "who", Type: verb.String, Required: true, Summary: "The bot or guest: @ops-bot."},
	{Name: "group", Type: verb.String, Required: true, Summary: "The group: sales."},
}

type memberCall struct{ who, group string }

func readMemberArgs(args verb.Args) (memberCall, error) {
	var m memberCall
	s, err := args.Need("who")
	if err != nil {
		return m, err
	}
	if m.who, err = whoArg(s); err != nil {
		return m, err
	}
	g, err := args.Need("group")
	if err != nil {
		return m, err
	}
	m.group = strings.TrimPrefix(strings.TrimSpace(g), "@")
	if m.group == store.GroupEveryone {
		return m, obs.E(obs.BadRequest, "argument group cannot be everyone: every team bot is in it and no guest can be", nil)
	}
	return m, nil
}

// settle finds the bot and the group.
func (m memberCall) settle(ctx context.Context, tx *workspace.Tx) (store.Principal, store.Group, *answer.Refusal, error) {
	w, ref, err := findWho(ctx, tx, m.who, false)
	if err != nil || ref != nil {
		return store.Principal{}, store.Group{}, ref, err
	}
	g, err := store.GroupByName(ctx, tx.Conn, m.group)
	if obs.CodeOf(err) == obs.NotFound {
		near, nerr := nearNames(ctx, tx, m.group, true)
		if nerr != nil {
			return store.Principal{}, store.Group{}, nil, nerr
		}
		fix := answer.C("library", "group", "name", m.group, "purpose", "…")
		return store.Principal{}, store.Group{}, &answer.Refusal{Code: obs.NotFound,
			Why: "There is no group named " + m.group + ".", Closest: near, Fix: &fix}, nil
	}
	return *w.bot, g, nil, err
}

// standing is the level p holds on each target the group's Grants cover.
func standing(ctx context.Context, tx *workspace.Tx, p store.Principal, gs []store.Grant) ([]grants.Level, error) {
	groups, err := store.GroupsOf(ctx, tx.Conn, p)
	if err != nil {
		return nil, err
	}
	w := grants.Who{ID: p.ID, Name: p.Name, Kind: p.Kind, Rank: store.RankWorking, Groups: groups}
	out := make([]grants.Level, len(gs))
	for i, g := range gs {
		d, err := grants.Decide(ctx, tx.Conn, w, grants.Read, grants.FromGrant(g).Target())
		if err != nil {
			return nil, err
		}
		out[i] = d.Held
	}
	return out, nil
}

// changes says what moved for one bot between two standings on the
// group's Grants.
func changes(gs []store.Grant, before, after []grants.Level) (string, int) {
	var parts []string
	for i, g := range gs {
		if before[i] != after[i] {
			parts = append(parts, fmt.Sprintf("%s (%s → %s)", grants.FromGrant(g), before[i], after[i]))
		}
	}
	if len(parts) > MaxList {
		parts = append(parts[:MaxList], fmt.Sprintf("and %d more", len(parts)-MaxList))
	}
	return strings.Join(parts, ", "), len(parts)
}

func groupGrants(ctx context.Context, tx *workspace.Tx, group string) ([]store.Grant, error) {
	return store.GrantsFor(ctx, tx.Conn, "", []string{group})
}

// memberChange runs join or leave: apply changes the membership and reports
// whether anything changed.
func memberChange(ctx context.Context, tx *workspace.Tx, m memberCall, op string, apply func(p store.Principal, g store.Group) (bool, error)) (answer.Answer, error) {
	p, g, ref, err := m.settle(ctx, tx)
	if err != nil || ref != nil {
		return answer.Answer{Refusal: ref}, err
	}
	gs, err := groupGrants(ctx, tx, g.Name)
	if err != nil {
		return answer.Answer{}, err
	}
	before, err := standing(ctx, tx, p, gs)
	if err != nil {
		return answer.Answer{}, err
	}
	did, err := apply(p, g)
	if err != nil {
		return answer.Answer{}, err
	}
	after, err := standing(ctx, tx, p, gs)
	if err != nil {
		return answer.Answer{}, err
	}
	ids, err := store.GroupMembers(ctx, tx.Conn, g.Name)
	if err != nil {
		return answer.Answer{}, err
	}
	moved, n := changes(gs, before, after)
	verbWord, gains, undoOp, to := "joins", "gains", "leave", "to"
	if op == "leave" {
		verbWord, gains, undoOp, to = "leaves", "loses", "join", "from"
	}
	changed := fmt.Sprintf("%s %s group %s", p.Name, verbWord, g.Name)
	switch {
	case !did && op == "join":
		changed = p.Name + " was already in group " + g.Name + ": nothing changed"
	case !did:
		changed = p.Name + " was not in group " + g.Name + ": nothing changed"
	case n > 0:
		changed += fmt.Sprintf(" and %s: %s", gains, moved)
	default:
		changed += fmt.Sprintf("; it %s nothing it does not hold otherwise", gains)
	}
	var checks answer.Checks
	checks.Add("group "+g.Name, fmt.Sprintf("%d Grant%s, %d member%s now", len(gs), plural(len(gs)), len(ids), plural(len(ids))))
	checks.Add("Grants by name to "+p.Name, "unchanged")
	st := &answer.Status{
		Did:     fmt.Sprintf("library %s  %s %s group %s", op, p.Name, to, g.Name),
		Where:   "group " + g.Name,
		Changed: changed,
		Checked: checks,
	}
	if did {
		undo := answer.C("library", undoOp, "who", "@"+p.Name, "group", g.Name)
		st.Undo = &undo
	} else {
		st.NoUndo = "nothing to undo"
	}
	return finish(tx, st, "", answer.C("look", "", "at", "@"+g.Name), answer.C("library", "view", "who", "@"+p.Name)), nil
}
