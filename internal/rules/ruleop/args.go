package ruleop

import (
	"strconv"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/store"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/itempath"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/rules"
)

const maxStatement = 300

// parseOn reads where a Rule goes: "finance/reports/" is a folder,
// "area:finance" an area, "table:leads" a table.
func parseOn(s string) (rules.On, error) {
	s = strings.TrimSpace(s)
	if kind, name, ok := strings.Cut(s, ":"); ok {
		name = strings.TrimSpace(name)
		switch strings.ToLower(strings.TrimSpace(kind)) {
		case "area":
			if name == "" {
				return rules.On{}, obs.E(obs.BadRequest, "argument on names no area: write area:<name>", nil)
			}
			return rules.On{Kind: rules.OnArea, Name: name}, nil
		case "table":
			if name == "" {
				return rules.On{}, obs.E(obs.BadRequest, "argument on names no table: write table:<name>", nil)
			}
			return rules.On{Kind: rules.OnTable, Name: name}, nil
		case "folder":
			s = name
		default:
			return rules.On{}, obs.E(obs.BadRequest, "argument on must be a folder such as finance/reports/, area:<name> or table:<name>", nil)
		}
	}
	if !strings.HasSuffix(s, "/") {
		return rules.On{}, obs.E(obs.BadRequest, "argument on must be a folder ending in /, such as finance/reports/, or area:<name>", nil)
	}
	f, err := itempath.CleanFolder("on", s)
	if err != nil {
		return rules.On{}, err
	}
	if f == "" {
		return rules.On{}, obs.E(obs.BadRequest, "argument on must name a folder, not the whole workspace", nil)
	}
	return rules.On{Kind: rules.OnFolder, Name: f}, nil
}

// onIssues says a Rule is attached where issues are kept, so it checks an
// issue's title and text.
func onIssues(on rules.On) bool {
	return on.Kind == rules.OnArea && on.Name == store.AreaIssues || on.Kind == rules.OnFolder && strings.HasPrefix(on.Name, store.FolderIssue)
}

// addition is a Rule to add, as the call described it.
type addition struct {
	rule      rules.Rule
	stated    bool // the statement was the caller's own
	paramArgs []string
}

func addArgs(args verb.Args, on rules.On) (addition, error) {
	var a addition
	if on.Name == "" {
		return a, obs.E(obs.BadRequest, "argument on is required for add: a folder such as finance/reports/, or area:<name>", nil)
	}
	ks, err := args.Need("kind")
	if err != nil {
		return a, obs.E(obs.BadRequest, "argument kind is required for add", nil)
	}
	kind, ok := rules.ParseKind(ks)
	if kind == rules.Adders {
		return a, obs.E(obs.BadRequest, "argument kind adders is made on a queue with queue op=create or queue op=change queue=<name> adders=[\"@who\"], and removed with adders=[]", nil)
	}
	if !ok {
		return a, obs.E(obs.BadRequest, "argument kind must be one of accepts, name, title, sources, headings, max_size, contains, excludes, refs_resolve, "+
			"or for a table required, one_of, matches, range, unique, no_delete, max_rows", nil)
	}
	switch {
	case on.Kind == rules.OnTable && !kind.ForTable():
		return a, obs.E(obs.BadRequest, "argument kind must be a table kind for on=table:…: required, one_of, matches, range, unique, no_delete or max_rows", nil)
	case on.Kind != rules.OnTable && kind.ForTable():
		return a, obs.E(obs.BadRequest, "argument kind "+string(kind)+" checks the rows of a table: write on=table:<name>", nil)
	case onIssues(on) && (kind == rules.Accepts || kind == rules.Name || kind == rules.Sources):
		return a, obs.E(obs.BadRequest, "argument kind "+string(kind)+" does not apply to issues, which hold no notes or docs, are named by number "+
			"and declare no sources: on issues/ use title, headings, max_size, contains, excludes or refs_resolve", nil)
	}
	var p rules.Params
	if p.Kinds, err = stringList(args, "kinds"); err != nil {
		return a, err
	}
	if p.Headings, err = stringList(args, "headings"); err != nil {
		return a, err
	}
	if p.Pattern, err = args.String("pattern"); err != nil {
		return a, err
	}
	if p.Text, err = args.String("text"); err != nil {
		return a, err
	}
	if p.Count, err = args.Int("count", 0); err != nil {
		return a, err
	}
	if p.Bytes, err = args.Int("bytes", 0); err != nil {
		return a, err
	}
	if err := tableParams(args, &p); err != nil {
		return a, err
	}
	if p, err = rules.Normalize(kind, p); err != nil {
		return a, err
	}
	statement, err := args.String("statement")
	if err != nil {
		return a, err
	}
	statement = strings.TrimSpace(statement)
	if strings.ContainsRune(statement, '\n') || len(statement) > maxStatement {
		return a, obs.Ef(obs.BadRequest, nil, "argument statement must be one line of at most %d bytes", maxStatement)
	}
	a.stated = statement != ""
	if !a.stated {
		statement = rules.DefaultStatement(kind, p)
	}
	a.rule = rules.Rule{On: on, Kind: kind, Params: p, Statement: statement}
	a.paramArgs = paramArgs(kind, p)
	return a, nil
}

// paramArgs are the call arguments that give a Rule its parameters, for an
// undo line that adds it again.
func paramArgs(k rules.Kind, p rules.Params) []string {
	switch k {
	case rules.Accepts:
		return []string{"kinds", strings.Join(p.Kinds, ",")}
	case rules.Name, rules.Title:
		if p.Pattern != "" {
			return []string{"pattern", p.Pattern}
		}
	case rules.Sources:
		return []string{"count", strconv.Itoa(p.Count)}
	case rules.Headings:
		return []string{"headings", strings.Join(p.Headings, ",")}
	case rules.MaxSize:
		return []string{"bytes", strconv.Itoa(p.Bytes)}
	case rules.Contains, rules.Excludes:
		return []string{"text", p.Text}
	case rules.Required, rules.Unique:
		return []string{"columns", strings.Join(p.Columns, ",")}
	case rules.OneOf:
		return []string{"column", p.Column, "values", strings.Join(p.Values, ",")}
	case rules.Matches:
		return []string{"column", p.Column, "pattern", p.Pattern}
	case rules.Range:
		out := []string{"column", p.Column}
		if p.Min != nil {
			out = append(out, "min", strconv.FormatFloat(*p.Min, 'g', -1, 64))
		}
		if p.Max != nil {
			out = append(out, "max", strconv.FormatFloat(*p.Max, 'g', -1, 64))
		}
		return out
	case rules.MaxRows:
		return []string{"rows", strconv.Itoa(p.Rows)}
	}
	return nil
}

// stringList accepts a list of strings, or one string of comma-separated
// items, which is how a call line writes a list.
func stringList(args verb.Args, name string) ([]string, error) {
	var raw []string
	if s, ok := args[name].(string); ok {
		raw = strings.Split(s, ",")
	} else {
		list, err := args.List(name)
		if err != nil {
			return nil, err
		}
		for _, v := range list {
			s, ok := v.(string)
			if !ok {
				return nil, obs.Ef(obs.BadRequest, nil, "argument %s must be a list of strings", name)
			}
			raw = append(raw, s)
		}
	}
	var out []string
	for _, s := range raw {
		if s = strings.TrimSpace(s); s != "" {
			out = append(out, s)
		}
	}
	return out, nil
}

// tableParams reads the parameters of the table kinds.
func tableParams(args verb.Args, p *rules.Params) error {
	var err error
	if p.Columns, err = stringList(args, "columns"); err != nil {
		return err
	}
	if p.Values, err = stringList(args, "values"); err != nil {
		return err
	}
	if p.Column, err = args.String("column"); err != nil {
		return err
	}
	if p.Rows, err = args.Int("rows", 0); err != nil {
		return err
	}
	for _, b := range []struct {
		name string
		to   **float64
	}{{"min", &p.Min}, {"max", &p.Max}} {
		if !args.Has(b.name) {
			continue
		}
		var f float64
		switch v := args[b.name].(type) {
		case float64:
			f = v
		case string:
			if f, err = strconv.ParseFloat(strings.TrimSpace(v), 64); err != nil {
				return obs.Ef(obs.BadRequest, nil, "argument %s must be a number", b.name)
			}
		default:
			return obs.Ef(obs.BadRequest, nil, "argument %s must be a number", b.name)
		}
		*b.to = &f
	}
	return nil
}

func itoa(n int) string { return strconv.Itoa(n) }
