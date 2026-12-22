package library

import (
	"context"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

var evictOp = verb.Op{
	Name:    "evict",
	Summary: "Evict a working bot or guest: its PAT stops, it leaves its groups, its Grants by name go, its custody passes to the librarian. What it filed stays.",
	Args: []verb.Arg{
		{Name: "who", Type: verb.String, Required: true, Summary: "The bot or guest: @ops-bot."},
	},
	Mutates: true,
	Rank:    rank,
	Build: func(args verb.Args) (verb.Work, error) {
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
			p := *w.bot
			switch {
			case p.ID == tx.Caller.ID:
				return answer.Answer{Refusal: &answer.Refusal{Code: obs.RankRequired,
					Why: "A bot cannot evict itself. A rank above you, or the human, can."}}, nil
			case p.Rank == store.RankChiefOfStaff || p.Rank == store.RankLibrarian:
				r := &answer.Refusal{Code: obs.RankRequired, Missing: "rank chief_of_staff, for evicting the librarian",
					Why: "The librarian is evicted by a rank above it: the Chief of Staff (staff op=evict) or the human."}
				if p.Rank == store.RankChiefOfStaff {
					r.Missing, r.Why = "the human, for evicting the Chief of Staff", "Only the human evicts the Chief of Staff, on the Veratheon website."
				}
				if p.Rank == store.RankLibrarian && tx.Caller.Rank == store.RankChiefOfStaff {
					fix := answer.C("staff", "evict", "who", "@"+p.Name)
					r.Fix = &fix
				}
				return answer.Answer{Refusal: r}, nil
			}
			st, err := Evict(ctx, tx, p)
			if err != nil {
				return answer.Answer{}, err
			}
			st.Did = "library " + st.Did
			return finish(tx, st, "", answer.C("library", "view")), nil
		}}, nil
	},
}
