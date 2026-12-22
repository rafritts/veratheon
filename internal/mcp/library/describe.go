package library

import (
	"context"
	"fmt"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/record"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

var describeOp = verb.Op{
	Name: "describe",
	Summary: "Everything one bot or guest stands on: rank, groups, every Grant that reaches it and through what, custody, its PAT, its open desk requests. " +
		"table= with history=off|on turns a table's row history off or on.",
	Example: []string{"who", "@sales-bot"},
	Args: []verb.Arg{
		{Name: "who", Type: verb.String, Summary: "The bot or guest: @ops-bot."},
		{Name: "table", Type: verb.String, Summary: "A table, with history."},
		{Name: "history", Type: verb.String, Summary: "off or on: whether the table's row changes are recorded."},
	},
	Rank: rank,
	Build: func(args verb.Args) (verb.Work, error) {
		if args.Has("table") {
			return tableHistory(args)
		}
		s, err := args.Need("who")
		if err != nil {
			return verb.Work{}, err
		}
		name, err := whoArg(s)
		if err != nil {
			return verb.Work{}, err
		}
		return verb.Work{Target: "@" + name, Run: func(ctx context.Context, tx *workspace.Tx) (answer.Answer, error) {
			w, ref, err := findWho(ctx, tx, name, false)
			if err != nil || ref != nil {
				return answer.Answer{Refusal: ref}, err
			}
			return describeBot(ctx, tx, *w.bot)
		}}, nil
	},
}

func describeBot(ctx context.Context, tx *workspace.Tx, p store.Principal) (answer.Answer, error) {
	groups, err := store.GroupsOf(ctx, tx.Conn, p)
	if err != nil {
		return answer.Answer{}, err
	}
	gs, err := store.GrantsFor(ctx, tx.Conn, p.ID, groups)
	if err != nil {
		return answer.Answer{}, err
	}
	held, err := store.CustodyHeldBy(ctx, tx.Conn, p.ID)
	if err != nil {
		return answer.Answer{}, err
	}
	var b strings.Builder
	fmt.Fprintf(&b, "library: @%s · %s", p.Name, rankWord(p))
	if p.Describes != "" {
		fmt.Fprintf(&b, " · says it is %s", answer.Clip(p.Describes, 80))
	}
	if p.Purpose != "" {
		fmt.Fprintf(&b, "\n  purpose: %s", answer.Clip(p.Purpose, 160))
	}
	fmt.Fprintf(&b, "\n  home folder: %s (write, always)", workspace.Caller{Name: p.Name, Kind: p.Kind}.HomeFolder())
	fmt.Fprintf(&b, "\n  groups: %s", orNone(strings.Join(groups, ", ")))
	var lines []string
	for _, g := range gs {
		via := "by name"
		if g.Group != "" {
			via = "through group " + g.Group
		}
		lines = append(lines, fmt.Sprintf("%s on %s, %s", g.Level, onText(g), via))
	}
	fmt.Fprintf(&b, "\n  Grants (%d): %s", len(lines), orNone(capList(lines)))
	var custody []string
	for _, c := range held {
		if c.Kind == "table" {
			custody = append(custody, "table "+c.Target)
		} else {
			custody = append(custody, c.Target)
		}
	}
	fmt.Fprintf(&b, "\n  custodian of: %s", orNone(capList(custody)))
	if c, found, err := store.ActiveCredential(ctx, tx.Conn, p.ID); err != nil {
		return answer.Answer{}, err
	} else if !found {
		b.WriteString("\n  PAT: none active")
	} else if !c.LapsesAt.IsZero() {
		fmt.Fprintf(&b, "\n  PAT: lapses %s", store.FormatTime(c.LapsesAt))
	} else {
		b.WriteString("\n  PAT: lasts until it is evicted")
	}
	open, total, err := store.DeskList(ctx, tx.Conn, store.DeskFilter{FiledBy: p.ID, OpenOnly: true, Limit: 3})
	if err != nil {
		return answer.Answer{}, err
	}
	var asks []string
	for _, d := range open {
		asks = append(asks, fmt.Sprintf("d%d %q", d.ID, answer.Clip(d.Ask, 60)))
	}
	fmt.Fprintf(&b, "\n  open desk requests (%d of %d): %s", len(open), total, orNone(strings.Join(asks, ", ")))
	return answer.Answer{Body: b.String(), Next: []answer.Call{
		answer.C("library", "view", "who", "@"+p.Name), answer.C("look", "", "at", "@"+p.Name)}}, nil
}

// tableHistory is describe table=… history=off|on.
func tableHistory(args verb.Args) (verb.Work, error) {
	table, err := args.Need("table")
	if err != nil {
		return verb.Work{}, err
	}
	h, err := args.Need("history")
	if err != nil || (h != "off" && h != "on") {
		return verb.Work{}, obs.E(obs.BadRequest, "argument history must be off or on", nil)
	}
	return verb.Work{Target: table, Mutates: true, Run: func(ctx context.Context, tx *workspace.Tx) (answer.Answer, error) {
		return record.SetHistory(ctx, tx, strings.TrimSpace(table), h == "on")
	}}, nil
}
