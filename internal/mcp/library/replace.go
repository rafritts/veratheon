package library

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

var replaceOp = verb.Op{
	Name: "replace",
	Summary: "Replace a working bot or guest with another: the other joins its groups, gets its Grants made by name and its custody, " +
		"and the first is evicted. dry_run=true shows everything that would change hands.",
	Args: []verb.Arg{
		{Name: "bot", Type: verb.String, Required: true, Summary: "The bot being replaced: @old-bot."},
		{Name: "with", Type: verb.String, Required: true, Summary: "The bot that takes its place: @new-bot.", Example: "@new-bot"},
	},
	Mutates: true,
	Rank:    rank,
	Build: func(args verb.Args) (verb.Work, error) {
		var names [2]string
		for i, a := range []string{"bot", "with"} {
			s, err := args.Need(a)
			if err != nil {
				return verb.Work{}, err
			}
			if names[i], err = whoArg(s); err != nil {
				return verb.Work{}, obs.Ef(obs.BadRequest, nil, "argument %s must name a bot, such as @ops-bot", a)
			}
		}
		if strings.EqualFold(names[0], names[1]) {
			return verb.Work{}, obs.E(obs.BadRequest, "arguments bot and with must name two different bots", nil)
		}
		return verb.Work{Target: "@" + names[0], Run: func(ctx context.Context, tx *workspace.Tx) (answer.Answer, error) {
			return replace(ctx, tx, names[0], names[1])
		}}, nil
	},
}

// replace hands one bot's place to another, then evicts the first. What it
// filed stays where it is, as in an eviction.
func replace(ctx context.Context, tx *workspace.Tx, oldName, newName string) (answer.Answer, error) {
	ow, ref, err := findWho(ctx, tx, oldName, false)
	if err != nil || ref != nil {
		return answer.Answer{Refusal: ref}, err
	}
	nw, ref, err := findWho(ctx, tx, newName, false)
	if err != nil || ref != nil {
		return answer.Answer{Refusal: ref}, err
	}
	old, nu := *ow.bot, *nw.bot
	if refusal := replaceable(tx, old, nu); refusal != nil {
		return answer.Answer{Refusal: refusal}, nil
	}
	groups, err := store.GroupsOf(ctx, tx.Conn, old)
	if err != nil {
		return answer.Answer{}, err
	}
	var joined []string
	for _, g := range groups {
		if g == store.GroupEveryone {
			continue
		}
		members, err := store.GroupMembers(ctx, tx.Conn, g)
		if err != nil {
			return answer.Answer{}, err
		}
		if slices.Contains(members, nu.ID) {
			continue
		}
		if err := store.AddMember(ctx, tx.Conn, g, nu.ID, tx.Now); err != nil {
			return answer.Answer{}, err
		}
		if err := recordStructure(ctx, tx, store.StructMembership, "@"+nu.Name+" in group "+g, "", "member"); err != nil {
			return answer.Answer{}, err
		}
		joined = append(joined, g)
	}
	byName, err := store.GrantsFor(ctx, tx.Conn, old.ID, nil)
	if err != nil {
		return answer.Answer{}, err
	}
	var granted []string
	for _, g := range byName {
		if g.PrincipalID != old.ID {
			continue
		}
		ng := nw.grant(g.Level, g.OnKind, g.Target)
		ng.MadeBy, ng.MadeAt = tx.Caller.ID, tx.Now
		has, err := store.HasGrant(ctx, tx.Conn, ng)
		if err != nil {
			return answer.Answer{}, err
		}
		if has {
			continue
		}
		if err := store.InsertGrant(ctx, tx.Conn, ng); err != nil {
			return answer.Answer{}, err
		}
		if err := recordStructure(ctx, tx, store.StructGrant, grantTarget(nw, onText(g)), "", g.Level); err != nil {
			return answer.Answer{}, err
		}
		granted = append(granted, g.Level+" on "+onText(g))
	}
	held, err := store.CustodyHeldBy(ctx, tx.Conn, old.ID)
	if err != nil {
		return answer.Answer{}, err
	}
	var custody []string
	for _, c := range held {
		if err := store.SetCustodian(ctx, tx.Conn, c.Kind, c.Target, nu.ID, tx.Now); err != nil {
			return answer.Answer{}, err
		}
		if err := recordStructure(ctx, tx, store.StructCustody, c.Kind+" "+c.Target, old.Name, nu.Name); err != nil {
			return answer.Answer{}, err
		}
		custody = append(custody, c.Kind+" "+c.Target)
	}
	st, err := Evict(ctx, tx, old)
	if err != nil {
		return answer.Answer{}, err
	}
	handed := fmt.Sprintf("%s took its place: joined %d group%s%s · %d Grant%s by name made to it%s · custody of %d thing%s%s",
		nu.Name, len(joined), plural(len(joined)), paren(joined), len(granted), plural(len(granted)), paren(granted),
		len(custody), plural(len(custody)), paren(custody))
	st.Did = fmt.Sprintf("library replace  %s with %s", old.Name, nu.Name)
	st.Changed = handed + " · " + st.Changed
	return finish(tx, st, "", answer.C("watch", "bot", "bot", "@"+nu.Name), answer.C("library", "describe", "who", "@"+nu.Name)), nil
}

// replaceable refuses what replace may not do: a bot replacing itself, a
// rank above the caller's reach, or a rank taking a working bot's place.
// An evicted bot is not found at all.
func replaceable(tx *workspace.Tx, old, nu store.Principal) *answer.Refusal {
	switch {
	case old.ID == tx.Caller.ID:
		return &answer.Refusal{Code: obs.RankRequired, Why: "A bot cannot replace itself. A rank above you, or the human, can."}
	case old.Rank == store.RankChiefOfStaff || old.Rank == store.RankLibrarian:
		return &answer.Refusal{Code: obs.RankRequired, Missing: "rank chief_of_staff, for replacing the librarian",
			Why: "library op=replace replaces a working bot or guest. The librarian is appointed and evicted by the Chief of Staff (staff op=appoint, staff op=evict)."}
	case !nu.Kind.Agent() || nu.Rank == store.RankChiefOfStaff || nu.Rank == store.RankLibrarian:
		return &answer.Refusal{Code: obs.BadRequest, Why: "A working bot or guest takes another's place; " + nu.Name + " is not one."}
	}
	return nil
}
