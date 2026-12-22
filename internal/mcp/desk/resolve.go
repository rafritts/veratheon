package desk

import (
	"context"
	"fmt"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/grants"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/library"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/roster"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

var resolveOp = verb.Op{
	Name:    "resolve",
	Summary: "Resolve a request: decision=granted (makes the Grant it names, in this call), declined or done, with a note to the bot.",
	Args: []verb.Arg{
		{Name: "id", Type: verb.String, Required: true, Summary: "The request: d12.", Example: "d12"},
		{Name: "decision", Type: verb.String, Required: true, Summary: "granted, declined or done.", Example: "granted"},
		{Name: "note", Type: verb.String, Summary: "Your reason, for the bot."},
	},
	Mutates: true,
	Rank:    "librarian",
	Build: func(args verb.Args) (verb.Work, error) {
		id, err := idArg(args)
		if err != nil {
			return verb.Work{}, err
		}
		decision, err := args.Need("decision")
		if err != nil {
			return verb.Work{}, err
		}
		if decision, err = ParseDecision(decision); err != nil {
			return verb.Work{}, err
		}
		text, err := args.String("note")
		if err != nil {
			return verb.Work{}, err
		}
		return verb.Work{Target: Ref(id), Run: func(ctx context.Context, tx *workspace.Tx) (answer.Answer, error) {
			return Resolve(ctx, tx, id, decision, strings.TrimSpace(text))
		}}, nil
	},
}

// ParseDecision reads granted, declined or done.
func ParseDecision(s string) (string, error) {
	switch d := strings.ToLower(strings.TrimSpace(s)); d {
	case store.DeskGranted, store.DeskDeclined, store.DeskDone:
		return d, nil
	}
	return "", obs.E(obs.BadRequest, "argument decision must be granted, declined or done", nil)
}

// Resolve closes a request. With decision granted and a request that names
// its Grant, it makes the Grant to the bot that filed it, by name, in the
// same change. The caller has already been allowed to resolve (librarian
// and above, or the human). The human API resolves through it.
func Resolve(ctx context.Context, tx *workspace.Tx, id int64, decision, text string) (answer.Answer, error) {
	d, err := store.DeskByID(ctx, tx.Conn, id)
	if obs.CodeOf(err) == obs.NotFound {
		fix := answer.C("desk", "list")
		return answer.Answer{Refusal: &answer.Refusal{Code: obs.NotFound, Why: "There is no desk request " + Ref(id) + ".", Fix: &fix}}, nil
	}
	if err != nil {
		return answer.Answer{}, err
	}
	if r := humanOnlyRefusal(tx, d); r != nil {
		return answer.Answer{Refusal: r}, nil
	}
	people, err := roster.Load(ctx, tx)
	if err != nil {
		return answer.Answer{}, err
	}
	if d.State != store.DeskOpen {
		fix := answer.C("desk", "list")
		return answer.Answer{Refusal: &answer.Refusal{Code: obs.Conflict,
			Why: fmt.Sprintf("Request %s was already resolved (%s by %s %s).", Ref(id), d.State, people.Name(d.ResolvedBy), answer.Ago(tx.Now, d.ResolvedAt)), Fix: &fix}}, nil
	}
	filer, err := store.PrincipalByID(ctx, tx.Conn, d.FiledBy)
	if err != nil {
		return answer.Answer{}, err
	}

	var granted *answer.Status
	if decision == store.DeskGranted && d.WantLevel != "" {
		if filer.Evicted {
			return answer.Answer{Refusal: &answer.Refusal{Code: obs.Conflict,
				Why: filer.Name + " has been evicted, so the Grant it asked for cannot be made. Resolve it declined or done."}}, nil
		}
		level, _ := grants.ParseLevel(d.WantLevel)
		on, err := grants.ParseOn("want", d.WantOn)
		if err == nil {
			on, err = grants.Resolve(ctx, tx.Conn, on)
		}
		if obs.CodeOf(err) == obs.NotFound || obs.CodeOf(err) == obs.BadRequest {
			return answer.Answer{Refusal: &answer.Refusal{Code: obs.NotFound,
				Why: "The Grant this request names is on " + d.WantOn + ", which no longer exists. Resolve it declined or done."}}, nil
		}
		if err != nil {
			return answer.Answer{}, err
		}
		if granted, err = library.GrantToBot(ctx, tx, filer, level, on); err != nil {
			return answer.Answer{}, err
		}
	}
	if err := store.ResolveDesk(ctx, tx.Conn, id, decision, text, tx.Caller.ID, tx.Now); err != nil {
		return answer.Answer{}, err
	}
	if tx.Caller.Rank == store.RankChiefOfStaff {
		tx.MarkOverride()
	}

	changed := fmt.Sprintf("%s %s for %s", Ref(id), decision, filer.Name)
	var checks answer.Checks
	st := &answer.Status{
		Did:    fmt.Sprintf("desk resolve  %s  (%s)", Ref(id), decision),
		Where:  "the desk · filed by " + filer.Name + " " + answer.Ago(tx.Now, d.FiledAt),
		NoUndo: "a resolution stands; " + filer.Name + " sees it in desk op=list and can file again",
	}
	switch {
	case granted != nil:
		changed += " · Grant made in this call: " + strings.TrimPrefix(granted.Did, "library grant  ") + " · " + granted.Changed
		checks = append(checks, granted.Checked...)
		st.Undo = granted.Undo
		st.NoUndo = ""
	case decision == store.DeskGranted:
		checks.Add("Grant", "none made: the request named no Grant; make one with library op=grant if it needs one")
	default:
		checks.Add("Grant", "none made")
	}
	if text == "" {
		checks.Add("note", "none: "+filer.Name+" sees the decision without a reason")
	} else {
		checks.Add("note", "kept for "+filer.Name)
	}
	st.Changed, st.Checked = changed, checks
	a := answer.Answer{Status: st, Next: []answer.Call{answer.C("desk", "list")}}
	if tx.DryRun {
		st.Did += "  · dry run: not applied"
		a.Body = "dry run: nothing was changed. Below is exactly what this call would do without dry_run=true."
	}
	return a, nil
}

// humanOnlyRefusal keeps a request left for the human (store.DeskRequest
// HumanOnly) to the human: a bot that resolved it as granted or done would
// hide from the human that a bot asked to publish or delete the workspace,
// with nothing done. The service resolves it when the human does the thing
// (library, workspace_human.go). Support may not either, as it may not
// make the change itself. Nil when the caller may resolve it.
func humanOnlyRefusal(tx *workspace.Tx, d store.DeskRequest) *answer.Refusal {
	if d.HumanOnly == "" || tx.Caller.Kind == store.KindHuman {
		return nil
	}
	what := "make this workspace public"
	if d.HumanOnly == store.HumanOnlyDeletion {
		what = "ask for this workspace's deletion"
	}
	if tx.Caller.Kind == store.KindSupport {
		return &answer.Refusal{Code: obs.NotForSupport, Missing: "the workspace's owner, for resolving " + Ref(d.ID)}
	}
	fix := answer.C("desk", "list")
	return &answer.Refusal{Code: obs.RankRequired, Missing: "the human, for resolving " + Ref(d.ID), Fix: &fix,
		Why: "Only the human resolves " + Ref(d.ID) + ": it asks them to " + what + ", which only a human can do. " +
			"It is resolved when they do it on the website's settings page, or decline it there. Nothing was changed; tell your human it is waiting for them."}
}
