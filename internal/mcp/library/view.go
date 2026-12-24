package library

import (
	"context"
	"fmt"
	"strings"

	"github.com/rafritts/veratheon/internal/mcp/answer"
	"github.com/rafritts/veratheon/internal/mcp/itempath"
	"github.com/rafritts/veratheon/internal/mcp/locate"
	"github.com/rafritts/veratheon/internal/mcp/verb"
	"github.com/rafritts/veratheon/internal/obs"
	"github.com/rafritts/veratheon/internal/rules"
	"github.com/rafritts/veratheon/internal/store"
	"github.com/rafritts/veratheon/internal/workspace"
)

var viewOp = verb.Op{
	Name:    "view",
	Summary: "How the workspace is organised: areas, Rules, and Conventions. on=<folder/, area:<name>, table:<name>> narrows it.",
	Args: []verb.Arg{
		{Name: "on", Type: verb.String, Summary: "Narrow to a folder (finance/), area (area:finance), or table (table:finance_ledger)."},
	},
	Build: func(args verb.Args) (verb.Work, error) {
		var target *place
		if s, err := args.String("on"); err != nil {
			return verb.Work{}, err
		} else if strings.TrimSpace(s) != "" {
			p, err := parsePlace("on", s)
			if err != nil {
				return verb.Work{}, err
			}
			target = &p
		}
		return verb.Work{Run: func(ctx context.Context, tx *workspace.Tx) (answer.Answer, error) {
			return view(ctx, tx, target)
		}}, nil
	},
}

// place is a folder, area, or table named by on=.
type place struct {
	kind string // "folder", "area", "table"
	name string
}

func (p place) String() string {
	switch p.kind {
	case "area", "table":
		return p.kind + " " + p.name
	}
	return p.name
}

// parsePlace parses on= in either colon form (area:finance, table:leads)
// or space form (area finance, table leads) or folder form (finance/).
func parsePlace(arg, s string) (place, error) {
	s = strings.TrimSpace(s)
	lower := strings.ToLower(s)
	switch {
	case strings.HasPrefix(lower, "area:"):
		name, err := cleanName(arg, s[len("area:"):])
		if err != nil {
			return place{}, err
		}
		return place{kind: "area", name: name}, nil
	case strings.HasPrefix(lower, "area "):
		name, err := cleanName(arg, s[len("area "):])
		if err != nil {
			return place{}, err
		}
		return place{kind: "area", name: name}, nil
	case strings.HasPrefix(lower, "table:"):
		name := strings.TrimSpace(s[len("table:"):])
		if name == "" {
			return place{}, obs.Ef(obs.BadRequest, nil, "argument %s names no table: write table:<name>", arg)
		}
		return place{kind: "table", name: name}, nil
	case strings.HasPrefix(lower, "table "):
		name := strings.TrimSpace(s[len("table "):])
		if name == "" {
			return place{}, obs.Ef(obs.BadRequest, nil, "argument %s names no table: write table:<name>", arg)
		}
		return place{kind: "table", name: name}, nil
	case strings.HasPrefix(lower, "folder:"):
		s = strings.TrimSpace(s[len("folder:"):])
	}
	if !strings.HasSuffix(s, "/") {
		return place{}, obs.Ef(obs.BadRequest, nil, "argument %s must be a folder ending in / (such as finance/), area:<name>, or table:<name>", arg)
	}
	f, err := itempath.CleanFolder(arg, s)
	if err != nil {
		return place{}, err
	}
	if f == "" {
		return place{}, obs.Ef(obs.BadRequest, nil, "argument %s must name a folder, not the whole workspace", arg)
	}
	return place{kind: "folder", name: f}, nil
}

// view is computed from the file, capped, and the same for the same file.
func view(ctx context.Context, tx *workspace.Tx, on *place) (answer.Answer, error) {
	areas, err := store.Areas(ctx, tx.Conn)
	if err != nil {
		return answer.Answer{}, err
	}
	allRules, err := rules.InForce(ctx, tx.Conn)
	if err != nil {
		return answer.Answer{}, err
	}
	ruleAreas, err := rules.Areas(ctx, tx.Conn)
	if err != nil {
		return answer.Answer{}, err
	}

	title := "library: view"
	var next []answer.Call
	var matchArea func(store.Area) bool
	var matchRule func(rules.Rule) bool
	showConvs := true
	convFolder := "library/"

	if on == nil {
		matchArea = func(store.Area) bool { return true }
		matchRule = func(rules.Rule) bool { return true }
		next = append(next, answer.C("library", "rule", "action", "list"), answer.C("look", ""))
	} else {
		var ref *answer.Refusal
		title, matchArea, matchRule, showConvs, convFolder, next, ref, err = resolveViewOn(ctx, tx, *on, areas, ruleAreas)
		if err != nil || ref != nil {
			return answer.Answer{Refusal: ref}, err
		}
	}

	var b strings.Builder
	b.WriteString(title)

	var areaLines []string
	for _, a := range areas {
		if !matchArea(a) {
			continue
		}
		areaLines = append(areaLines, formatAreaLine(a))
	}
	section(&b, "areas", areaLines, len(areas), "\n    ")

	var ruleLines []string
	for _, r := range allRules {
		if !matchRule(r) {
			continue
		}
		ruleLines = append(ruleLines, fmt.Sprintf("Rule %d · on %s · %s: %s", r.ID, r.On, r.Kind, r.Requires()))
	}
	section(&b, "Rules", ruleLines, len(allRules), "\n    ")

	var convLines []string
	if showConvs {
		convs, totalConvs, err := store.NotesUnder(ctx, tx.Conn, convFolder, MaxList+1)
		if err != nil {
			return answer.Answer{}, err
		}
		for _, n := range convs {
			if n.Title != "" {
				convLines = append(convLines, n.Path+" — "+n.Title)
			} else {
				convLines = append(convLines, n.Path)
			}
		}
		section(&b, "Conventions", convLines, totalConvs, "\n    ")
	}

	tx.Count(obs.Counts{RowsReturned: int64(len(areaLines) + len(ruleLines) + len(convLines))})
	return answer.Answer{Body: b.String(), Next: next}, nil
}

func resolveViewOn(ctx context.Context, tx *workspace.Tx, on place, areas []store.Area, ruleAreas []rules.Area) (
	title string,
	matchArea func(store.Area) bool,
	matchRule func(rules.Rule) bool,
	showConvs bool,
	convFolder string,
	next []answer.Call,
	ref *answer.Refusal,
	err error,
) {
	switch on.kind {
	case "area":
		a, aerr := store.AreaByName(ctx, tx.Conn, on.name)
		if obs.CodeOf(aerr) == obs.NotFound {
			fix := answer.C("library", "view")
			return "", nil, nil, false, "", nil, &answer.Refusal{Code: obs.NotFound, Why: "There is no area named " + on.name + ".", Fix: &fix}, nil
		}
		if aerr != nil {
			return "", nil, nil, false, "", nil, nil, aerr
		}
		title = "library: view · on=" + on.String() + "\n  area " + a.Name
		matchArea = func(x store.Area) bool { return x.Name == a.Name }
		matchRule = func(r rules.Rule) bool { return ruleInArea(r, a) }
		next = []answer.Call{answer.C("library", "describe", "area", a.Name), answer.C("look", "", "at", a.Folder)}
		return title, matchArea, matchRule, false, "", next, nil, nil

	case "table":
		exists, terr := store.TableExists(ctx, tx.Conn, on.name)
		if terr != nil {
			return "", nil, nil, false, "", nil, nil, terr
		}
		if !exists {
			fix := answer.C("record", "tables")
			return "", nil, nil, false, "", nil, &answer.Refusal{Code: obs.NotFound, Why: "There is no table named " + on.name + ".", Fix: &fix}, nil
		}
		pl, perr := locate.Table(ctx, tx, on.name)
		if perr != nil {
			return "", nil, nil, false, "", nil, nil, perr
		}
		title = "library: view · on=" + on.String() + "\n  " + pl.String()
		matchArea = func(x store.Area) bool { return pl.Area != "" && x.Name == pl.Area }
		matchRule = func(r rules.Rule) bool {
			return r.On.Kind == rules.OnTable && strings.EqualFold(r.On.Name, on.name)
		}
		next = []answer.Call{answer.C("library", "describe", "table", on.name), answer.C("record", "describe", "table", on.name)}
		return title, matchArea, matchRule, false, "", next, nil, nil

	default: // folder
		pl, perr := locate.Path(ctx, tx, on.name)
		if perr != nil {
			return "", nil, nil, false, "", nil, nil, perr
		}
		title = "library: view · on=" + on.String() + "\n  " + pl.String()
		matchArea = func(x store.Area) bool { return pl.Area != "" && x.Name == pl.Area }
		matchRule = func(r rules.Rule) bool {
			return (r.On.Kind == rules.OnFolder && r.On.Name == on.name) || rules.Applies(r, on.name+"x", ruleAreas)
		}
		if strings.HasPrefix(on.name, "library/") {
			showConvs, convFolder = true, on.name
		}
		next = []answer.Call{answer.C("look", "", "at", on.name)}
		if pl.Area != "" {
			next = append(next, answer.C("library", "describe", "area", pl.Area))
		}
		return title, matchArea, matchRule, showConvs, convFolder, next, nil, nil
	}
}

func formatAreaLine(a store.Area) string {
	state := ""
	if a.Archived {
		state = " (archived)"
	}
	if a.TablePrefix != "" {
		return fmt.Sprintf("%s%s · %s · tables %s… — %s", a.Name, state, a.Folder, a.TablePrefix, a.Purpose)
	}
	return fmt.Sprintf("%s%s · %s — %s", a.Name, state, a.Folder, a.Purpose)
}

// section writes "name (N of M): …", capped.
func section(b *strings.Builder, name string, lines []string, total int, sep string) {
	shown := lines
	if len(shown) > MaxList {
		shown = shown[:MaxList]
	}
	fmt.Fprintf(b, "\n  %s (%d of %d):", name, min(len(lines), total), total)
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
	if total > len(shown) && len(lines) > len(shown) {
		fmt.Fprintf(b, "%s… and %d more: narrow with on=", sep, total-len(shown))
	}
}
