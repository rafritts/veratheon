package library

import (
	"context"
	"fmt"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/grants"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/roster"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

var viewOp = verb.Op{
	Name:    "view",
	Summary: "How the workspace is organised: groups and members, Grants, custodians. who=@x or on=<folder/, table x, area x> narrows it.",
	Args: []verb.Arg{
		{Name: "who", Type: verb.String, Summary: "Narrow to a bot or group: @sales."},
		{Name: "on", Type: verb.String, Summary: `Narrow to what covers this.`},
	},
	Rank: rank,
	Build: func(args verb.Args) (verb.Work, error) {
		var f viewFilter
		if s, err := args.String("who"); err != nil {
			return verb.Work{}, err
		} else if strings.TrimSpace(s) != "" {
			if f.who, err = whoArg(s); err != nil {
				return verb.Work{}, err
			}
		}
		if s, err := args.String("on"); err != nil {
			return verb.Work{}, err
		} else if strings.TrimSpace(s) != "" {
			o, err := grants.ParseOn("on", s)
			if err != nil {
				return verb.Work{}, err
			}
			f.on = &o
		}
		if f.who != "" && f.on != nil {
			return verb.Work{}, obs.E(obs.BadRequest, "argument who and argument on narrow the view in different ways; send one", nil)
		}
		return verb.Work{Run: func(ctx context.Context, tx *workspace.Tx) (answer.Answer, error) {
			return view(ctx, tx, f)
		}}, nil
	},
}

type viewFilter struct {
	who string
	on  *grants.On
}

// view is computed from the file, capped, and the same for the same file.
func view(ctx context.Context, tx *workspace.Tx, f viewFilter) (answer.Answer, error) {
	ps, err := principalsByID(ctx, tx)
	if err != nil {
		return answer.Answer{}, err
	}
	allGroups, err := store.Groups(ctx, tx.Conn)
	if err != nil {
		return answer.Answer{}, err
	}
	allGrants, err := store.AllGrants(ctx, tx.Conn)
	if err != nil {
		return answer.Answer{}, err
	}
	allCustody, err := store.AllCustody(ctx, tx.Conn)
	if err != nil {
		return answer.Answer{}, err
	}
	areas, err := store.Areas(ctx, tx.Conn)
	if err != nil {
		return answer.Answer{}, err
	}
	keep := keepAll()
	title := "library: view"
	var next []answer.Call
	switch {
	case f.who != "":
		w, ref, err := findWho(ctx, tx, f.who, true)
		if err != nil || ref != nil {
			return answer.Answer{Refusal: ref}, err
		}
		if keep, err = keepWho(ctx, tx, w); err != nil {
			return answer.Answer{}, err
		}
		title += " · who=" + w.Ref() + " (" + w.String() + ")"
		next = append(next, answer.C("library", "describe", "who", w.Ref()))
	case f.on != nil:
		on, err := grants.Resolve(ctx, tx.Conn, *f.on)
		if obs.CodeOf(err) == obs.NotFound {
			return answer.Answer{Refusal: &answer.Refusal{Code: obs.NotFound, Why: "There is no " + describeOn(*f.on) + "."}}, nil
		}
		if err != nil {
			return answer.Answer{}, err
		}
		keep = keepOn(on, areas)
		title += " · on=" + on.String()
		where, err := whereOf(ctx, tx, on)
		if err != nil {
			return answer.Answer{}, err
		}
		title += "\n  " + where
	}

	var b strings.Builder
	b.WriteString(title)

	var groupLines []string
	for _, g := range allGroups {
		if !keep.group(g.Name) {
			continue
		}
		ms, err := members(ctx, tx, who{group: &g})
		if err != nil {
			return answer.Answer{}, err
		}
		var names []string
		for _, m := range ms {
			names = append(names, m.Name)
		}
		line := fmt.Sprintf("%s (%d", g.Name, len(names))
		if g.Name != store.GroupEveryone && len(names) > 0 {
			line += ": " + capNames(names, 4)
		}
		groupLines = append(groupLines, line+")")
	}
	if f.on == nil {
		section(&b, "groups", groupLines, len(allGroups), " · ")
	}

	var grantLines []string
	for _, g := range allGrants {
		if !keep.grant(g) {
			continue
		}
		subject := "group " + g.Group
		if g.PrincipalID != "" {
			subject = "bot " + ps[g.PrincipalID].Name
		}
		grantLines = append(grantLines, fmt.Sprintf("%-22s %-6s %s", subject, g.Level, onText(g)))
	}
	section(&b, "Grants", grantLines, len(allGrants), "\n    ")

	var custodyLines, unnamed []string
	named := 0
	for _, c := range allCustody {
		if c.Custodian != "" {
			named++
		}
		if !keep.custody(c) {
			continue
		}
		what := c.Target
		if c.Kind == "table" {
			what = "table " + c.Target
		}
		if c.Custodian == "" {
			unnamed = append(unnamed, what)
			continue
		}
		custodyLines = append(custodyLines, what+" "+ps[c.Custodian].Name)
	}
	section(&b, "custodians", custodyLines, named, " · ")
	if len(unnamed) > 0 {
		people, err := roster.Load(ctx, tx)
		if err != nil {
			return answer.Answer{}, err
		}
		fmt.Fprintf(&b, "\n  no custodian named (%d): %s; answering for them: %s", len(unnamed), capList(unnamed), people.Custodian(tx, ""))
	}
	tx.Count(obs.Counts{RowsReturned: int64(len(groupLines) + len(grantLines) + len(custodyLines))})
	next = append(next, answer.C("desk", "list"))
	if f.who == "" && f.on == nil {
		next = append(next, answer.C("library", "grant", "who", "@…", "level", "read", "on", "…"))
	}
	return answer.Answer{Body: b.String(), Next: next}, nil
}

// section writes "name (N of M): …", capped.
func section(b *strings.Builder, name string, lines []string, total int, sep string) {
	shown := lines
	if len(shown) > MaxList {
		shown = shown[:MaxList]
	}
	fmt.Fprintf(b, "\n  %s (%d of %d):", name, len(lines), total)
	if len(lines) == 0 {
		b.WriteString(" none")
		return
	}
	if strings.HasPrefix(sep, "\n") {
		b.WriteString(sep)
	} else {
		b.WriteByte(' ')
	}
	b.WriteString(strings.Join(shown, sep))
	if len(lines) > len(shown) {
		fmt.Fprintf(b, "%s… and %d more: narrow with who= or on=", sep, len(lines)-len(shown))
	}
}

func capNames(names []string, n int) string {
	if len(names) <= n {
		return strings.Join(names, ", ")
	}
	return strings.Join(names[:n], ", ") + fmt.Sprintf(" and %d more", len(names)-n)
}
