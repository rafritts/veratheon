// Package ruleop is library op=rule: the librarian adds, lists and removes
// Rules (VERATHEON_APP.md "Rules and declarations"). It is one op with an
// action argument, because the design lists one library op for Rules; the
// library verb includes Op in its list of ops.
//
// Adding a Rule never rewrites or refuses what is already stored: it
// reports which existing notes would break it, so the librarian knows what
// the next write to each will meet.
package ruleop

import (
	"context"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/rules"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// Op is library op=rule.
var Op = verb.Op{
	Name: "rule",
	Summary: "Add, list or remove Rules: what must be true of what is stored in a folder, an area or a table. " +
		"Folder and area kinds: accepts, name, title, sources, headings, max_size, contains, excludes, refs_resolve. " +
		"Table kinds (on=table:<name>): required, one_of, matches, range, unique, no_delete, max_rows. dry_run on add lists the notes that would break it.",
	Mutates: true,
	Rank:    string(store.RankLibrarian),
	Args: []verb.Arg{
		{Name: "action", Type: verb.String, Required: true, Summary: "add, list or remove.", Example: "list"},
		{Name: "on", Type: verb.String, Summary: "Where: a folder such as finance/reports/, area:<name> or table:<name>. For list, the place whose Rules to show."},
		{Name: "kind", Type: verb.String, Summary: "For add: what the Rule requires (see the summary)."},
		{Name: "statement", Type: verb.String, Summary: "For add: the Rule in plain words, shown to every bot it stops. A plain one is written if left out. One line, at most 300 bytes."},
		{Name: "kinds", Type: verb.List, Summary: "accepts: the kinds of item the place takes: note, doc."},
		{Name: "pattern", Type: verb.String, Summary: "name, title: a pattern with * ? and [a-z], such as q?-*."},
		{Name: "count", Type: verb.Integer, Summary: "sources: how many sources a write must name (default 1)."},
		{Name: "headings", Type: verb.List, Summary: "headings: the heading texts a note must have."},
		{Name: "bytes", Type: verb.Integer, Summary: "max_size: the largest text allowed, in bytes."},
		{Name: "text", Type: verb.String, Summary: "contains, excludes: the exact text."},
		{Name: "columns", Type: verb.List, Summary: "required, unique: the columns."},
		{Name: "column", Type: verb.String, Summary: "one_of, matches, range: the column."},
		{Name: "values", Type: verb.List, Summary: "one_of: the allowed values."},
		{Name: "min", Type: verb.String, Summary: "range: the smallest number allowed."},
		{Name: "max", Type: verb.String, Summary: "range: the largest number allowed."},
		{Name: "rows", Type: verb.Integer, Summary: "max_rows: the most rows the table may hold."},
		{Name: "id", Type: verb.Integer, Summary: "For remove: the Rule's number."},
	},
	Build: build,
}

func build(args verb.Args) (verb.Work, error) {
	action, err := args.Need("action")
	if err != nil {
		return verb.Work{}, err
	}
	var on rules.On
	if s, err := args.String("on"); err != nil {
		return verb.Work{}, err
	} else if strings.TrimSpace(s) != "" {
		if on, err = parseOn(s); err != nil {
			return verb.Work{}, err
		}
	}
	var run func(ctx context.Context, tx *workspace.Tx) (answer.Answer, error)
	target := on.Name
	switch strings.ToLower(strings.TrimSpace(action)) {
	case "add":
		a, err := addArgs(args, on)
		if err != nil {
			return verb.Work{}, err
		}
		run = func(ctx context.Context, tx *workspace.Tx) (answer.Answer, error) { return runAdd(ctx, tx, a) }
	case "list":
		run = func(ctx context.Context, tx *workspace.Tx) (answer.Answer, error) { return runList(ctx, tx, on) }
	case "remove":
		id, err := args.Int("id", 0)
		if err != nil {
			return verb.Work{}, err
		}
		if id < 1 {
			return verb.Work{}, obs.E(obs.BadRequest, "argument id is required for remove: the Rule's number", nil)
		}
		target = "rule " + itoa(id)
		run = func(ctx context.Context, tx *workspace.Tx) (answer.Answer, error) {
			return runRemove(ctx, tx, int64(id))
		}
	default:
		return verb.Work{}, obs.E(obs.BadRequest, "argument action must be add, list or remove", nil)
	}
	return verb.Work{Target: target, Run: func(ctx context.Context, tx *workspace.Tx) (answer.Answer, error) {
		if r := rankRefusal(tx); r != nil {
			return answer.Answer{Refusal: r}, nil
		}
		return run(ctx, tx)
	}}, nil
}

// rankRefusal repeats the door's rank check, so the op is safe whichever
// door runs it.
func rankRefusal(tx *workspace.Tx) *answer.Refusal {
	switch tx.Caller.Rank {
	case store.RankLibrarian, store.RankChiefOfStaff, store.RankHuman:
		return nil
	}
	return &answer.Refusal{Code: obs.RankRequired, Missing: "rank librarian or above, for library op=rule",
		Why: "Rules are made by the librarian. Nothing was changed."}
}
