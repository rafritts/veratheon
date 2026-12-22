package library

import (
	"context"
	"fmt"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

var groupOp = verb.Op{
	Name:    "group",
	Summary: "Create a group (name and purpose), describe it (name alone), or remove it (remove=true). everyone cannot be removed.",
	Args: []verb.Arg{
		{Name: "name", Type: verb.String, Required: true, Summary: "Its name: sales. 1 to 40 lower case letters, digits and hyphens.", Mend: verb.MendName('-', 40)},
		{Name: "purpose", Type: verb.String, Summary: "One line on what it is for, at most 300 bytes. Given for a new name, creates it."},
		{Name: "remove", Type: verb.Boolean, Summary: "true removes it, with its memberships and Grants."},
	},
	Mutates: true,
	Rank:    rank,
	Build:   buildGroup,
}

type groupArgs struct {
	name, purpose string
	remove        bool
}

func buildGroup(args verb.Args) (verb.Work, error) {
	var g groupArgs
	n, err := args.Need("name")
	if err != nil {
		return verb.Work{}, err
	}
	if g.name, err = cleanName("name", n); err != nil {
		return verb.Work{}, err
	}
	p, err := args.String("purpose")
	if err != nil {
		return verb.Work{}, err
	}
	if g.purpose, err = oneLine("purpose", p); err != nil {
		return verb.Work{}, err
	}
	if g.remove, err = args.Bool("remove"); err != nil {
		return verb.Work{}, err
	}
	if g.remove && g.purpose != "" {
		return verb.Work{}, obs.E(obs.BadRequest, "argument remove cannot be sent with purpose", nil)
	}
	return verb.Work{Target: "@" + g.name, Run: func(ctx context.Context, tx *workspace.Tx) (answer.Answer, error) {
		existing, err := store.GroupByName(ctx, tx.Conn, g.name)
		exists := err == nil
		if err != nil && obs.CodeOf(err) != obs.NotFound {
			return answer.Answer{}, err
		}
		switch {
		case g.remove:
			if !exists {
				return answer.Answer{Refusal: noGroup(g.name)}, nil
			}
			return removeGroup(ctx, tx, existing)
		case g.purpose != "" && exists:
			fix := answer.C("library", "group", "name", g.name)
			return answer.Answer{Refusal: &answer.Refusal{Code: obs.Conflict,
				Why: "A group named " + g.name + " already exists.", Fix: &fix}}, nil
		case g.purpose != "":
			return createGroup(ctx, tx, g)
		case !exists:
			r := noGroup(g.name)
			fix := answer.C("library", "group", "name", g.name, "purpose", "…")
			r.Fix = &fix
			return answer.Answer{Refusal: r}, nil
		}
		return describeGroup(ctx, tx, existing)
	}}, nil
}

func noGroup(name string) *answer.Refusal {
	fix := answer.C("library", "view")
	return &answer.Refusal{Code: obs.NotFound, Why: "There is no group named " + name + ".", Fix: &fix}
}

func createGroup(ctx context.Context, tx *workspace.Tx, g groupArgs) (answer.Answer, error) {
	if err := store.InsertGroup(ctx, tx.Conn, g.name, g.purpose, tx.Now); err != nil {
		return answer.Answer{}, err
	}
	if err := recordStructure(ctx, tx, store.StructGroup, "group "+g.name, "", "exists: "+g.purpose); err != nil {
		return answer.Answer{}, err
	}
	var checks answer.Checks
	checks.Add("name", "free")
	checks.Add("Grants", "none yet, so membership gives nothing until one is made")
	undo := answer.C("library", "group", "name", g.name, "remove", "true")
	st := &answer.Status{
		Did:     "library group  " + g.name + "  (created)",
		Where:   "group " + g.name,
		Changed: "group " + g.name + " exists, with no members and no Grants",
		Checked: checks,
		Undo:    &undo,
	}
	return finish(tx, st, "",
		answer.C("library", "grant", "who", "@"+g.name, "level", "read", "on", "…"),
		answer.C("library", "join", "who", "@…", "group", g.name)), nil
}

func removeGroup(ctx context.Context, tx *workspace.Tx, g store.Group) (answer.Answer, error) {
	if g.Builtin {
		return answer.Answer{Refusal: &answer.Refusal{Code: obs.BadRequest,
			Why: "everyone is built in and cannot be removed: every team bot is in it."}}, nil
	}
	ids, err := store.GroupMembers(ctx, tx.Conn, g.Name)
	if err != nil {
		return answer.Answer{}, err
	}
	gs, err := groupGrants(ctx, tx, g.Name)
	if err != nil {
		return answer.Answer{}, err
	}
	people, err := principalsByID(ctx, tx)
	if err != nil {
		return answer.Answer{}, err
	}
	var names []string
	for _, id := range ids {
		names = append(names, people[id].Name)
	}
	var grantNames []string
	for _, gr := range gs {
		grantNames = append(grantNames, gr.Level+" on "+onText(gr))
	}
	freed, err := store.UnassignIssues(ctx, tx.Conn, store.AssignGroup, g.Name, tx.Caller.ID, "group "+g.Name+" was removed", tx.Now)
	if err != nil {
		return answer.Answer{}, err
	}
	if err := store.DeleteGroup(ctx, tx.Conn, g.Name); err != nil {
		return answer.Answer{}, err
	}
	gone := fmt.Sprintf("exists: %s · %d member%s, %d Grant%s", g.Purpose, len(ids), plural(len(ids)), len(gs), plural(len(gs)))
	if err := recordStructure(ctx, tx, store.StructGroup, "group "+g.Name, gone, ""); err != nil {
		return answer.Answer{}, err
	}
	changed := fmt.Sprintf("group %s removed · %d member%s left it", g.Name, len(ids), plural(len(ids)))
	if len(names) > 0 {
		changed += " (" + capList(names) + ")"
	}
	changed += fmt.Sprintf(" · %d Grant%s went with it", len(gs), plural(len(gs)))
	if len(freed) > 0 {
		changed += fmt.Sprintf(" · %d active issue%s assigned to it now unassigned (%s)", len(freed), plural(len(freed)), capList(issueRefs(freed)))
	}
	if len(grantNames) > 0 {
		changed += " (" + capList(grantNames) + ")"
	}
	var checks answer.Checks
	checks.Add("Grants by name", "unchanged: only the group's own Grants went")
	st := &answer.Status{
		Did:     "library group  " + g.Name + "  (removed)",
		Where:   "group " + g.Name,
		Changed: changed,
		Checked: checks,
		NoUndo:  "partly: library op=group name=" + g.Name + " purpose=… makes it again, empty; then join its members and make its Grants again",
	}
	return finish(tx, st, "", answer.C("library", "view")), nil
}

func describeGroup(ctx context.Context, tx *workspace.Tx, g store.Group) (answer.Answer, error) {
	reach, err := members(ctx, tx, who{group: &g})
	if err != nil {
		return answer.Answer{}, err
	}
	gs, err := groupGrants(ctx, tx, g.Name)
	if err != nil {
		return answer.Answer{}, err
	}
	var b strings.Builder
	fmt.Fprintf(&b, "library: group %s\n  purpose: %s", g.Name, g.Purpose)
	var names []string
	for _, p := range reach {
		names = append(names, p.Name)
	}
	fmt.Fprintf(&b, "\n  members (%d): %s", len(names), orNone(capList(names)))
	var grantNames []string
	for _, gr := range gs {
		grantNames = append(grantNames, gr.Level+" on "+onText(gr))
	}
	fmt.Fprintf(&b, "\n  Grants (%d): %s", len(gs), orNone(capList(grantNames)))
	next := []answer.Call{answer.C("library", "view", "who", "@"+g.Name)}
	if !g.Builtin {
		next = append(next, answer.C("library", "join", "who", "@…", "group", g.Name))
	}
	return answer.Answer{Body: b.String(), Next: next}, nil
}
