package watch

import (
	"context"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/grants"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/roster"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

var grantsOp = verb.Op{
	Name:    "grants",
	Summary: "The Grants from the data's side: at=<place> says who can read, write or manage it and through what; bot=@x what reaches it; neither, every Grant with its use, unused ones and ones wider than their use.",
	Args:    []verb.Arg{argAt, argBot, argDays},
	Rank:    rank,
	Build: func(args verb.Args) (verb.Work, error) {
		at, err := args.String("at")
		if err != nil {
			return verb.Work{}, err
		}
		at = strings.TrimSpace(at)
		bot, err := botName(args, "bot")
		if err != nil {
			return verb.Work{}, err
		}
		if at != "" && bot != "" {
			return verb.Work{}, obs.E(obs.BadRequest, "argument at and argument bot look from different sides; send one", nil)
		}
		n, err := days(args, useDays)
		if err != nil {
			return verb.Work{}, err
		}
		target := "watch"
		if at != "" {
			target = at
		}
		return verb.Work{Target: target, Run: func(ctx context.Context, tx *workspace.Tx) (answer.Answer, error) {
			people, err := roster.Load(ctx, tx)
			if err != nil {
				return answer.Answer{}, err
			}
			switch {
			case at != "":
				t, ref, err := placeOf(ctx, tx, at)
				if err != nil || ref != nil {
					return answer.Answer{Refusal: ref}, err
				}
				return grantsOn(ctx, tx, people, t, n)
			case bot != "":
				p, ref := findBot(people, bot)
				if ref != nil {
					return answer.Answer{Refusal: ref}, nil
				}
				return grantsOfBot(ctx, tx, people, p, n)
			}
			return allGrants(ctx, tx, people, n)
		}}, nil
	},
}

// place is a target named by at=, with how calls and answers name it.
type place struct {
	target grants.Target
	label  string // "ops/runbook", "folder ops/", "table ops_log", "area ops"
	arg    string // as at= takes it
}

// placeOf reads at=: "table x", "area x", a folder ending in "/", a note
// path, or a bare name that is an area or a table.
func placeOf(ctx context.Context, tx *workspace.Tx, at string) (place, *answer.Refusal, error) {
	at = strings.TrimPrefix(strings.TrimSpace(at), "#")
	switch {
	case strings.HasSuffix(at, "/"):
		f := grants.Folder(at)
		return place{f, "folder " + f.Name, f.Name}, nil, nil
	case strings.Contains(at, "/") && !strings.HasPrefix(at, "table ") && !strings.HasPrefix(at, "area "):
		it := grants.Item(at)
		return place{it, it.Name, it.Name}, nil, nil
	}
	on, err := grants.ParseOn("at", at)
	if err == nil {
		on, err = grants.Resolve(ctx, tx.Conn, on)
	}
	if err != nil {
		if obs.CodeOf(err) == obs.NotFound || obs.CodeOf(err) == obs.BadRequest {
			fix := answer.C("watch", "tree")
			return place{}, &answer.Refusal{Code: obs.NotFound, Fix: &fix,
				Why: "at= names nothing here: give a note path, a folder ending in /, table <name> or area <name>."}, nil
		}
		return place{}, nil, err
	}
	return place{on.Target(), on.String(), on.String()}, nil, nil
}
