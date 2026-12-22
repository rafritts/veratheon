package source

import (
	"context"
	"strconv"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/grants"
	"github.com/rafritts/veratheon-tyrant/internal/lineage"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/grantcheck"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/roster"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/refs"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

var declareOp = verb.Op{
	Name:    "declare",
	Summary: "Say what a note or table was made from. Adds to what is declared; the same source twice is kept once. Needs write on the item.",
	Mutates: true,
	Args: []verb.Arg{
		{Name: "item", Type: verb.String, Required: true, Summary: "A note path, table or #reference; for trace, a pointer too."},
		{Name: "sources", Type: verb.List, Required: true, Summary: "Paths, tables, #references, pointer names or plain text; at most 20.", Example: `["#general/notes", "general_leads"]`},
	},
	Build: buildDeclare,
}

func buildDeclare(args verb.Args) (verb.Work, error) {
	name, err := args.Need("item")
	if err != nil {
		return verb.Work{}, err
	}
	sources, err := Sources(args)
	if err != nil {
		return verb.Work{}, err
	}
	if len(sources) == 0 {
		return verb.Work{}, obs.E(obs.BadRequest, "argument sources is required: what the item was made from", nil)
	}
	return verb.Work{Target: strings.TrimSpace(name), Run: func(ctx context.Context, tx *workspace.Tx) (answer.Answer, error) {
		return runDeclare(ctx, tx, strings.TrimSpace(name), sources)
	}}, nil
}

// Sources reads a sources argument: a list of strings, or one string.
func Sources(args verb.Args) ([]string, error) {
	if s, ok := args["sources"].(string); ok {
		if strings.TrimSpace(s) == "" {
			return nil, nil
		}
		return []string{s}, nil
	}
	list, err := args.List("sources")
	if err != nil {
		return nil, err
	}
	var out []string
	for _, v := range list {
		s, ok := v.(string)
		if !ok {
			return nil, obs.E(obs.BadRequest, "argument sources must be a list of strings", nil)
		}
		if strings.TrimSpace(s) != "" {
			out = append(out, s)
		}
	}
	if len(out) > lineage.MaxSources {
		return nil, obs.Ef(obs.BadRequest, nil, "argument sources may hold at most %d sources", lineage.MaxSources)
	}
	return out, nil
}

func runDeclare(ctx context.Context, tx *workspace.Tx, name string, sources []string) (answer.Answer, error) {
	people, err := roster.Load(ctx, tx)
	if err != nil {
		return answer.Answer{}, err
	}
	gate := grantcheck.NewGate(tx)
	it, refused, err := findItem(ctx, tx, gate, name, false, func(c string) answer.Call {
		return answer.C("source", "declare", "item", c, "sources", "…")
	})
	if err != nil || refused != nil {
		return deref(refused), err
	}
	if r, err := grantcheck.Allow(ctx, tx, people, grants.Write, it.target()); err != nil || r != nil {
		return answer.Answer{Refusal: r}, err
	}
	rs := &refs.Resolver{Conn: tx.Conn, Readable: gate.Readable}
	plan, err := lineage.MakePlan(ctx, tx.Conn, rs, it.thing, sources)
	if err != nil {
		return answer.Answer{}, err
	}
	added, err := lineage.Apply(ctx, tx.Conn, plan, it.thing, it.version, tx.Caller.ID, tx.Now)
	if err != nil {
		return answer.Answer{}, err
	}
	tx.Count(obs.Counts{RowsChanged: int64(added)})
	at, err := where(ctx, tx, people, it)
	if err != nil {
		return answer.Answer{}, err
	}
	shown, err := addedLine(ctx, tx, gate, plan, added)
	if err != nil {
		return answer.Answer{}, err
	}
	var checks answer.Checks
	checks.Add("sources", Finding(plan, added))
	st := &answer.Status{
		Did:     "source declare  " + it.name,
		Where:   at,
		Changed: shown,
		Checked: checks,
		NoUndo:  "none: a declared source is kept; lineage is best-effort and is only ever added to",
	}
	a := answer.Answer{Status: st, Next: []answer.Call{answer.C("source", "trace", "item", it.name)}}
	if it.thing.Kind == "note" || it.thing.Kind == "doc" {
		a.Next = append(a.Next, answer.LookAt(it.name))
	}
	if tx.DryRun {
		st.Did += "  · dry run: not applied"
		a.Body = "dry run: nothing was changed. Below is exactly what this call would do without dry_run=true."
	}
	return a, nil
}

// addedLine is the changed: line: what was added, each as the caller may
// see it.
func addedLine(ctx context.Context, tx *workspace.Tx, gate *grantcheck.Gate, plan lineage.Plan, added int) (string, error) {
	if added == 0 {
		return "nothing new: every source sent was declared already", nil
	}
	can := visible(ctx, tx, gate)
	var parts []string
	for _, s := range plan.Sources {
		if !s.Fresh {
			continue
		}
		if len(parts) == 5 {
			parts = append(parts, strconv.Itoa(added-5)+" more")
			break
		}
		sh, err := lineage.Show(ctx, tx.Conn, s.Thing, can)
		if err != nil {
			return "", err
		}
		parts = append(parts, sh.Line())
	}
	return answer.Count(added, "source") + " added: " + strings.Join(parts, " · "), nil
}

// Finding is the sources part of a checked: line after a declaration.
func Finding(plan lineage.Plan, added int) string {
	total := plan.Stored + added
	s := "none declared"
	if total > 0 {
		s = strconv.Itoa(total) + " declared"
	}
	if have := len(plan.Sources) - added; have > 0 {
		s += " · already declared before: " + strconv.Itoa(have)
	}
	var text []string
	for _, src := range plan.Sources {
		if src.AsText != "" {
			text = append(text, src.AsText)
		}
	}
	if len(text) > 0 {
		s += " · kept as plain text: " + strings.Join(text[:min(len(text), 2)], "; ")
	}
	if plan.Self > 0 {
		s += " · an item is not its own source; " + answer.Count(plan.Self, "source") + " dropped"
	}
	return s
}

func deref(a *answer.Answer) answer.Answer {
	if a == nil {
		return answer.Answer{}
	}
	return *a
}
