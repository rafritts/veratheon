package desk

import (
	"context"
	"fmt"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/grants"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/grantcheck"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/roster"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

var fileOp = verb.Op{
	Name:    "file",
	Summary: "File a request to the librarian: a Grant, a new place for something, anything else. Say why with why=.",
	Args: []verb.Arg{
		{Name: "ask", Type: verb.String, Required: true, Summary: "What you need; at most 2000 bytes.", Example: "I need the Grant for read on finance/"},
		{Name: "want", Type: verb.String, Summary: `The Grant, if it is one: "<level> on <place>", such as "read on finance/", "write on table sales_leads" or "read on area sales". Only the Grant: who and why go in ask and why.`, Example: "read on finance/"},
	},
	Example: []string{"ask", "I need the Grant for read on finance/", "want", "read on finance/", "why", "to total the Q3 invoices"},
	Mutates: true,
	Build: func(args verb.Args) (verb.Work, error) {
		ask, err := args.Need("ask")
		if err != nil {
			return verb.Work{}, err
		}
		ask = strings.TrimSpace(ask)
		if len(ask) > 2000 {
			return verb.Work{}, obs.E(obs.BadRequest, "argument ask must be at most 2000 bytes", nil)
		}
		var want *grants.Want
		if args.Has("want") && args["want"] != nil {
			w, err := grants.ParseWant("want", args["want"])
			if err != nil {
				return verb.Work{}, err
			}
			want = &w
		}
		return verb.Work{Target: "desk", Run: func(ctx context.Context, tx *workspace.Tx) (answer.Answer, error) {
			return file(ctx, tx, ask, want)
		}}, nil
	},
}

// File records a request for a principal. enter op=request files an
// agent's wants through it. It returns the request's id.
func File(ctx context.Context, tx *workspace.Tx, by string, ask, why string, want *grants.Want) (int64, error) {
	d := store.DeskRequest{FiledBy: by, Ask: ask, Why: why, FiledAt: tx.Now}
	if want != nil {
		d.WantLevel, d.WantOn = want.Level.String(), want.On.String()
	}
	return store.FileDesk(ctx, tx.Conn, d)
}

func file(ctx context.Context, tx *workspace.Tx, ask string, want *grants.Want) (answer.Answer, error) {
	why := strings.TrimSpace(tx.Why)
	if why == "…" {
		why = ""
	}
	var checks answer.Checks
	if want != nil {
		on, err := grants.Resolve(ctx, tx.Conn, want.On)
		if obs.CodeOf(err) == obs.NotFound {
			fix := answer.C("look", "")
			return answer.Answer{Refusal: &answer.Refusal{Code: obs.NotFound,
				Why: "The Grant asked for is on " + want.On.String() + ", which is neither an area nor a table. A folder ends in \"/\".", Fix: &fix}}, nil
		}
		if err != nil {
			return answer.Answer{}, err
		}
		want.On = on
		d, err := tx.Decide(want.Level, on.Target())
		if err != nil {
			return answer.Answer{}, err
		}
		if d.Held >= want.Level {
			return answer.Answer{Refusal: &answer.Refusal{Code: obs.Conflict,
				Why: fmt.Sprintf("You already hold %s on %s (%s), so there is nothing to ask for.", d.Held, on, grantcheck.Have(d))}}, nil
		}
		dup, err := openDuplicate(ctx, tx, *want)
		if err != nil {
			return answer.Answer{}, err
		}
		if dup != 0 {
			fix := answer.C("desk", "list")
			return answer.Answer{Refusal: &answer.Refusal{Code: obs.Conflict,
				Why: fmt.Sprintf("You already asked for %s in %s, which is still open.", want, Ref(dup)), Fix: &fix}}, nil
		}
		checks.Add("want", want.String()+": a Grant that can be made in one call")
		checks.Add("you hold there now", grantcheck.Have(d))
	} else {
		checks.Add("want", "none named, so it is resolved by hand")
	}
	if why == "" {
		checks.Add("why", "none given (add why=… next time; it helps whoever resolves it decide)")
	} else {
		checks.Add("why", "given")
	}
	id, err := File(ctx, tx, tx.Caller.ID, ask, why, want)
	if err != nil {
		return answer.Answer{}, err
	}
	people, err := roster.Load(ctx, tx)
	if err != nil {
		return answer.Answer{}, err
	}
	// Whoever answers for what names no custodian resolves the desk.
	resolver := people.Custodian(tx, "")
	short, _, _ := strings.Cut(resolver, " (")
	changed := fmt.Sprintf("request %s filed: %q", Ref(id), answer.Clip(ask, 90))
	if want != nil {
		changed += " · wants " + want.String()
	}
	st := &answer.Status{
		Did:     "desk file  " + Ref(id) + "  (open)",
		Where:   "the desk · resolved by " + resolver + " or the human",
		Changed: changed,
		Checked: checks,
		NoUndo:  "a request cannot be withdrawn; it stays open until it is resolved",
	}
	lead := "Filed. Veratheon wakes nobody: " + resolver + " sees it the next time it lists the desk. Meanwhile, carry on with what does not need it, and tell your human it is waiting for " +
		short + " (or for them, on the website); desk op=list shows when it is resolved."
	wait, calls, err := conventionWait(ctx, tx, ask, short)
	if err != nil {
		return answer.Answer{}, err
	}
	a := answer.Answer{Status: st, Body: lead + wait, Next: append(calls, answer.C("desk", "list"))}
	if tx.DryRun {
		st.Did += "  · dry run: not applied"
		a.Body = "dry run: nothing was changed. Below is exactly what this call would do without dry_run=true."
	}
	return a, nil
}

func openDuplicate(ctx context.Context, tx *workspace.Tx, w grants.Want) (int64, error) {
	open, _, err := store.DeskList(ctx, tx.Conn, store.DeskFilter{FiledBy: tx.Caller.ID, OpenOnly: true, Limit: 1000})
	if err != nil {
		return 0, err
	}
	for _, d := range open {
		if d.WantLevel == w.Level.String() && d.WantOn == w.On.String() {
			return d.ID, nil
		}
	}
	return 0, nil
}
