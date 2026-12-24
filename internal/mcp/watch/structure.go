package watch

import (
	"context"
	"fmt"
	"strings"

	"github.com/rafritts/veratheon/internal/mcp/answer"
	"github.com/rafritts/veratheon/internal/mcp/roster"
	"github.com/rafritts/veratheon/internal/mcp/verb"
	"github.com/rafritts/veratheon/internal/obs"
	"github.com/rafritts/veratheon/internal/rules"
	"github.com/rafritts/veratheon/internal/store"
	"github.com/rafritts/veratheon/internal/workspace"
)

var structureOp = verb.Op{
	Name:    "structure",
	Summary: "The shape of the workspace: areas, prefixes, tables, Rules; where it is inconsistent; and what changed in the structure since= (default 7d).",
	Args:    []verb.Arg{argSince},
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
	areas  []store.Area
	rules  []rules.Rule
	tables map[string]string // name → area
}

func readShape(ctx context.Context, tx *workspace.Tx) (shape, error) {
	var s shape
	var err error
	if s.areas, err = store.Areas(ctx, tx.Conn); err != nil {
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
	odd := inconsistencies(s)
	live := 0
	for _, a := range s.areas {
		if !a.Archived {
			live++
		}
	}
	var b strings.Builder
	fmt.Fprintf(&b, "watch op=structure: %s (%d archived) · %s in force · %s · %s",
		count(int64(live), "area"), len(s.areas)-live,
		count(int64(len(s.rules)), "Rule"), count(int64(len(s.tables)), "table"),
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
		b.WriteString("\n    " + s.areaLine(a))
	}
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
	b.WriteString("\n  checked: Rules on archived or missing areas, Rules on unregistered tables, tables outside every area")
	if err := structureChanges(ctx, tx, people, &b, spec); err != nil {
		return answer.Answer{}, err
	}
	tx.Count(obs.Counts{RowsReturned: int64(shown + len(odd))})
	return answer.Answer{Body: b.String(), Next: []answer.Call{answer.C("watch", "tree"),
		answer.C("library", "view"), answer.C("watch", "log", "verb", "library", "since", "7d")}}, nil
}

func (s shape) areaLine(a store.Area) string {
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
	line += fmt.Sprintf(" · %s", count(int64(rs), "Rule"))
	return line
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
