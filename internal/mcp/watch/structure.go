package watch

import (
	"context"
	"fmt"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/locate"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/roster"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/rules"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

var structureOp = verb.Op{
	Name:    "structure",
	Summary: "The shape of the workspace: areas, prefixes, tables, Rules, groups, custodians; where it is inconsistent; and who changed the structure since= (default 7d).",
	Args:    []verb.Arg{argSince},
	Rank:    rank,
	Build: func(args verb.Args) (verb.Work, error) {
		spec, err := readFilter(args)
		if err != nil {
			return verb.Work{}, err
		}
		return verb.Work{Target: "watch", Run: func(ctx context.Context, tx *workspace.Tx) (answer.Answer, error) {
			return structure(ctx, tx, spec)
		}}, nil
	},
}

// shape is what the workspace is made of, read once.
type shape struct {
	areas   []store.Area
	groups  []store.Group
	grants  []store.Grant
	custody []store.Custody
	rules   []rules.Rule
	tables  map[string]string // name → area
}

func readShape(ctx context.Context, tx *workspace.Tx) (shape, error) {
	var s shape
	var err error
	if s.areas, err = store.Areas(ctx, tx.Conn); err != nil {
		return s, err
	}
	if s.groups, err = store.Groups(ctx, tx.Conn); err != nil {
		return s, err
	}
	if s.grants, err = store.AllGrants(ctx, tx.Conn); err != nil {
		return s, err
	}
	if s.custody, err = store.AllCustody(ctx, tx.Conn); err != nil {
		return s, err
	}
	if s.rules, err = rules.InForce(ctx, tx.Conn); err != nil {
		return s, err
	}
	s.tables = map[string]string{}
	rows, err := tx.Conn.QueryContext(ctx, `SELECT name, area FROM v_tables ORDER BY name`)
	if err != nil {
		return s, obs.E(obs.Internal, "list tables", err)
	}
	defer rows.Close()
	for rows.Next() {
		var n, a string
		if err := rows.Scan(&n, &a); err != nil {
			return s, obs.E(obs.Internal, "read table", err)
		}
		s.tables[n] = a
	}
	return s, rows.Err()
}

func structure(ctx context.Context, tx *workspace.Tx, spec filterSpec) (answer.Answer, error) {
	people, err := roster.Load(ctx, tx)
	if err != nil {
		return answer.Answer{}, err
	}
	s, err := readShape(ctx, tx)
	if err != nil {
		return answer.Answer{}, err
	}
	odd, err := inconsistencies(ctx, tx, people, s)
	if err != nil {
		return answer.Answer{}, err
	}
	live := 0
	for _, a := range s.areas {
		if !a.Archived {
			live++
		}
	}
	var b strings.Builder
	fmt.Fprintf(&b, "watch op=structure: %s (%d archived) · %s · %s · %s in force · %s · %s · %s",
		count(int64(live), "area"), len(s.areas)-live, count(int64(len(s.groups)), "group"), count(int64(len(s.grants)), "Grant"),
		count(int64(len(s.rules)), "Rule"), count(int64(len(s.custody)), "custody row"), count(int64(len(s.tables)), "table"),
		count(int64(len(odd)), "inconsistency"))
	fmt.Fprintf(&b, "\n  areas (%s):", ofTotal(min(live, MaxList), live))
	shown := 0
	for _, a := range s.areas {
		if a.Archived {
			continue
		}
		if shown == MaxList {
			b.WriteString("\n    … watch op=tree shows every folder")
			break
		}
		shown++
		b.WriteString("\n    " + s.areaLine(ctx, tx, people, a))
	}
	var gl []string
	for _, g := range s.groups {
		ms, err := groupSize(ctx, tx, people, g.Name)
		if err != nil {
			return answer.Answer{}, err
		}
		gl = append(gl, fmt.Sprintf("%s (%d, %s)", g.Name, ms, count(int64(s.grantsTo(g.Name)), "Grant")))
	}
	fmt.Fprintf(&b, "\n  groups (members, Grants): %s", orNone(capJoin(gl, 8)))
	fmt.Fprintf(&b, "\n  inconsistencies (%s):", ofTotal(min(len(odd), MaxList), len(odd)))
	if len(odd) == 0 {
		b.WriteString(" none found: every check below came back clean")
	}
	for i, o := range odd {
		if i == MaxList {
			break
		}
		b.WriteString("\n    " + o)
	}
	if si := standIns(s); len(si) > 0 {
		fmt.Fprintf(&b, "\n  no custodian named, so %s answers (%d): %s · to name one: library op=custody on=<folder/> to=@bot",
			people.Custodian(tx, ""), len(si), capJoin(si, 6))
	}
	b.WriteString("\n  checked: custodians evicted, Grants to evicted bots, Grants and Rules on what is gone, groups with no members, tables outside every area")
	if err := structureChanges(ctx, tx, people, &b, spec); err != nil {
		return answer.Answer{}, err
	}
	tx.Count(obs.Counts{RowsReturned: int64(shown + len(odd))})
	return answer.Answer{Body: b.String(), Next: []answer.Call{answer.C("watch", "tree"), answer.C("watch", "grants"),
		answer.C("library", "view"), answer.C("watch", "log", "verb", "library", "since", "7d")}}, nil
}

func (s shape) areaLine(ctx context.Context, tx *workspace.Tx, people *roster.People, a store.Area) string {
	line := a.Folder + "  area " + a.Name
	if a.TablePrefix != "" {
		n := 0
		for _, ar := range s.tables {
			if ar == a.Name {
				n++
			}
		}
		line += fmt.Sprintf(" · prefix %s, %s", a.TablePrefix, count(int64(n), "table"))
	}
	rs := 0
	for _, r := range s.rules {
		if (r.On.Kind == rules.OnArea && r.On.Name == a.Name) || (r.On.Kind == rules.OnFolder && strings.HasPrefix(r.On.Name, a.Folder)) ||
			(r.On.Kind == rules.OnTable && s.tables[r.On.Name] == a.Name) {
			rs++
		}
	}
	gs := 0
	for _, g := range s.grants {
		if (g.OnKind == "area" && g.Target == a.Name) || (g.OnKind == "folder" && strings.HasPrefix(g.Target, a.Folder)) {
			gs++
		}
	}
	line += fmt.Sprintf(" · %s · %s", count(int64(rs), "Rule"), count(int64(gs), "Grant"))
	if loc, err := locate.Path(ctx, tx, people, a.Folder); err == nil {
		line += " · custodian " + loc.Custodian
	}
	return line
}

func (s shape) grantsTo(group string) int {
	n := 0
	for _, g := range s.grants {
		if g.Group == group {
			n++
		}
	}
	return n
}

func groupSize(ctx context.Context, tx *workspace.Tx, people *roster.People, name string) (int, error) {
	ids, _, err := groupMembers(ctx, tx, people, name)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, id := range ids {
		if p, ok := byID(people, id); ok && !p.Evicted {
			n++
		}
	}
	return n, nil
}

// structureChanges lists the changes to the structure in the window, each
// with its value before and after, newest last.
func structureChanges(ctx context.Context, tx *workspace.Tx, people *roster.People, b *strings.Builder, spec filterSpec) error {
	f, ref, err := spec.resolve(ctx, tx, people, "7d")
	if err != nil {
		return err
	}
	if ref != nil {
		return nil
	}
	cs, err := structureIn(ctx, tx, f)
	if err != nil {
		return err
	}
	fmt.Fprintf(b, "\n  changes to the structure %s: %s", f.window(tx.Now), count(int64(len(cs)), "change"))
	if len(cs) == 0 {
		return nil
	}
	b.WriteString(" (" + byKind(cs) + ")")
	shown := cs
	if len(shown) > maxStructureLines {
		shown = shown[len(shown)-maxStructureLines:]
		fmt.Fprintf(b, "\n    the latest %d; watch op=log verb=library shows every call", maxStructureLines)
	}
	for _, c := range shown {
		b.WriteString("\n    " + c.line(people, tx.Now))
	}
	return nil
}
