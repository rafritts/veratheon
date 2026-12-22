package staff

import (
	"context"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/library"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

var evictOp = verb.Op{
	Name:    "evict",
	Summary: "Evict the librarian or any bot or guest: its PAT stops, it leaves its groups, its Grants by name go, its custody passes to the librarian. What it filed stays.",
	Args: []verb.Arg{
		{Name: "who", Type: verb.String, Required: true, Summary: "The bot: @librarian-bot."},
	},
	Mutates: true,
	Rank:    rank,
	Build: func(args verb.Args) (verb.Work, error) {
		s, err := args.Need("who")
		if err != nil {
			return verb.Work{}, err
		}
		name := strings.TrimPrefix(strings.TrimSpace(s), "@")
		if name == "" || strings.ContainsAny(name, " /#@") {
			return verb.Work{}, obs.E(obs.BadRequest, "argument who must name a bot, such as @librarian-bot", nil)
		}
		return verb.Work{Target: "@" + name, Run: func(ctx context.Context, tx *workspace.Tx) (answer.Answer, error) {
			p, err := store.PrincipalByName(ctx, tx.Conn, name)
			if obs.CodeOf(err) == obs.NotFound || (err == nil && (!p.Kind.Agent() || p.Evicted)) {
				fix := answer.C("look", "")
				return answer.Answer{Refusal: &answer.Refusal{Code: obs.NotFound, Why: "There is no bot named @" + name + " in this workspace.", Fix: &fix}}, nil
			}
			if err != nil {
				return answer.Answer{}, err
			}
			if p.ID == tx.Caller.ID || p.Rank == store.RankChiefOfStaff {
				return answer.Answer{Refusal: &answer.Refusal{Code: obs.RankRequired, Missing: "the human, for evicting the Chief of Staff",
					Why: "Only the human replaces the Chief of Staff, on the Veratheon website."}}, nil
			}
			st, err := library.Evict(ctx, tx, p)
			if err != nil {
				return answer.Answer{}, err
			}
			st.Did = "staff " + st.Did
			a := answer.Answer{Status: st, Next: []answer.Call{answer.C("enter", "briefing")}}
			if p.Rank == store.RankLibrarian {
				a.Next = append([]answer.Call{answer.C("staff", "appoint")}, a.Next...)
			}
			if tx.DryRun {
				st.Did += "  · dry run: not applied"
				a.Body = "dry run: nothing was changed. Below is exactly what this call would do without dry_run=true."
			}
			return a, nil
		}}, nil
	},
}
