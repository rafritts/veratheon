package look

import (
	"context"
	"fmt"
	"strings"

	"github.com/rafritts/veratheon/internal/mcp/answer"
	"github.com/rafritts/veratheon/internal/mcp/queue"
	"github.com/rafritts/veratheon/internal/mcp/roster"
	"github.com/rafritts/veratheon/internal/mcp/verb"
	"github.com/rafritts/veratheon/internal/obs"
	"github.com/rafritts/veratheon/internal/refs"
	"github.com/rafritts/veratheon/internal/store"
	"github.com/rafritts/veratheon/internal/workspace"
)

// maxResolve is the most references one resolve call takes.
const maxResolve = 10

var resolveOp = verb.Op{
	Name: "resolve",
	Summary: "Say what a reference is and the exact call that fetches it; for a row, whether it is there now. " +
		"It never returns the data: the call does, fresh.",
	Args: []verb.Arg{
		{Name: "ref", Type: verb.String, Required: true, Summary: "One or more references, such as @tyrant, #finance/q3-summary L21-34, #finance/q3-summary v6..v7 or #leads/42; at most 10."},
	},
	Build: buildResolve,
}

func buildResolve(args verb.Args) (verb.Work, error) {
	s, err := args.Need("ref")
	if err != nil {
		return verb.Work{}, err
	}
	rs := refs.Parse(s)
	if len(rs) == 0 {
		return verb.Work{}, obs.E(obs.BadRequest, "argument ref must hold references such as @tyrant or #finance/q3-summary", nil)
	}
	if len(rs) > maxResolve {
		return verb.Work{}, obs.Ef(obs.BadRequest, nil, "argument ref may hold at most %d references", maxResolve)
	}
	var names []string
	for _, r := range rs {
		names = append(names, r.String())
	}
	return verb.Work{Target: strings.Join(names, " "), Run: func(ctx context.Context, tx *workspace.Tx) (answer.Answer, error) {
		return runResolve(ctx, tx, rs)
	}}, nil
}

// runResolve answers like the shell's type: what each name stands for and
// the real call underneath. It never fetches the data itself; that is a
// decided rule, because a copy is out of date the moment it is made.
func runResolve(ctx context.Context, tx *workspace.Tx, rs []refs.Ref) (answer.Answer, error) {
	people, err := roster.Load(ctx, tx)
	if err != nil {
		return answer.Answer{}, err
	}
	resolver := &refs.Resolver{Conn: tx.Conn}
	var blocks []string
	var next []answer.Call
	var closest []string
	missing := 0
	for _, r := range rs {
		t, err := resolver.Resolve(ctx, r)
		if err != nil {
			return answer.Answer{}, err
		}
		is, calls, err := describe(ctx, tx, t)
		if err != nil {
			return answer.Answer{}, err
		}
		lines := []string{"resolve: " + r.String()}
		if h := t.Handle; h != nil {
			lines = append(lines, fmt.Sprintf("  handle: made by %s %s", people.Who(tx, h.MadeBy), answer.Ago(tx.Now, h.MadeAt)))
			if t.What != refs.Missing {
				lines = append(lines, "  names: "+t.Named.String())
			}
		}
		lines = append(lines, "  is:    "+is)
		for i, c := range calls {
			tag := "  call:  "
			if i > 0 {
				tag = "         "
			}
			lines = append(lines, tag+c.String())
			next = append(next, c)
		}
		if t.What == refs.Missing {
			missing++
			closest = append(closest, t.Nearest...)
			if len(t.Nearest) > 0 {
				lines = append(lines, "  nearest: "+strings.Join(t.Nearest, ", "))
			} else if h := t.Hint(); h != "" {
				lines = append(lines, "  links: "+h)
			}
		}
		blocks = append(blocks, strings.Join(lines, "\n"))
	}
	tx.Count(obs.Counts{RowsReturned: int64(len(rs))})
	a := answer.Answer{Body: strings.Join(blocks, "\n\n"), Next: next}
	if missing == len(rs) {
		a.Refusal = &answer.Refusal{Code: obs.NotFound, Why: "Nothing in this workspace goes by that name.", Closest: closest}
		if len(closest) > 0 {
			fix := answer.C("look", "resolve", "ref", closest[0])
			a.Refusal.Fix = &fix
		}
	}
	if len(a.Next) == 0 {
		a.Next = []answer.Call{answer.C("look", "")}
	}
	return a, nil
}

// describe says what a target is and the calls that fetch it.
func describe(ctx context.Context, tx *workspace.Tx, t refs.Target) (is string, calls []answer.Call, err error) {
	r := t.Effective()
	switch t.What {
	case refs.Principal:
		is := fmt.Sprintf("%s %s", t.Is(), t.Principal.Name)
		if t.Principal.Kind == store.KindHuman && t.Principal.Name == store.HumanName {
			is = "the human"
		}
		return is, []answer.Call{answer.C("look", "", "at", "@"+t.Principal.Name)}, nil
	case refs.Table, refs.Row:
		return describeTable(ctx, tx, t)
	case refs.Issue:
		is := fmt.Sprintf("issue %s, %s: %q", t.Ref.String(), strings.ReplaceAll(t.Issue.Status, "_", " "), answer.Clip(t.Issue.Title, 80))
		return is, []answer.Call{answer.C("issue", "read", "id", fmt.Sprint(t.Issue.ID))}, nil
	case refs.Queue:
		return "queue " + t.Queue.Name, []answer.Call{answer.C("queue", "read", "queue", t.Queue.Name)}, nil
	case refs.Item:
		return fmt.Sprintf("item %s of queue %s, %s", queue.Short(t.Item.ID), t.Item.Queue, t.Item.State), []answer.Call{answer.C("queue", "read", "id", fmt.Sprint(t.Item.ID))}, nil
	case refs.Missing:
		if t.Handle != nil {
			return "nothing now: what the handle named was removed or dropped", nil, nil
		}
		return "nothing by that name", nil, nil
	}
	verbName, kind, path, version, lines := "note", "note", t.Note.Path, t.Note.Version, t.Note.Lines
	if t.What == refs.Doc {
		verbName, kind, path, version, lines = "doc", "doc", t.Doc.Path, t.Doc.Version, -1
	}
	args := []string{"path", path}
	call := func() answer.Call { return answer.C(verbName, "read", args...) }
	var out []answer.Call
	switch {
	case r.From > 0 && lines >= 0:
		to := max(r.From, min(r.To, lines))
		is = fmt.Sprintf("lines %d–%d of %s %s (version %d, %s)", r.From, to, kind, path, version, answer.Lines(lines))
		if r.From > lines {
			is = fmt.Sprintf("lines %d–%d of %s %s, which has only %s", r.From, r.To, kind, path, answer.Lines(lines))
		}
		args = append(args, "lines", fmt.Sprintf("%d-%d", r.From, max(r.From, r.To)))
	case r.From > 0:
		is = fmt.Sprintf("lines %d–%d of the text of %s %s (version %d)", r.From, max(r.From, r.To), kind, path, version)
		args = append(args, "lines", fmt.Sprintf("%d-%d", r.From, max(r.From, r.To)))
	case r.VersionTo > 0:
		to := min(r.VersionTo, version)
		from := min(r.Version, to)
		is = fmt.Sprintf("the change from version %d to %d of %s %s (current is %d)", from, to, kind, path, version)
		if r.VersionTo > version {
			is = fmt.Sprintf("the change from version %d to %d of %s %s, which has only reached version %d", r.Version, r.VersionTo, kind, path, version)
		}
		if t.What == refs.Doc {
			is += "; docs are not diffed: read each version"
			out = []answer.Call{answer.C("doc", "read", "path", path, "version", fmt.Sprint(from)), answer.C("doc", "read", "path", path, "version", fmt.Sprint(to))}
		} else {
			out = []answer.Call{answer.C("note", "diff", "path", path, "from", fmt.Sprint(from), "to", fmt.Sprint(to))}
		}
	case r.Version > 0 && r.Version <= version:
		is = fmt.Sprintf("version %d of %s %s (current is %d)", r.Version, kind, path, version)
		args = append(args, "version", fmt.Sprint(r.Version))
	case r.Version > 0:
		is = fmt.Sprintf("version %d of %s %s, which has only reached version %d", r.Version, kind, path, version)
		args = append(args, "version", fmt.Sprint(version))
	case t.What == refs.Doc:
		is = fmt.Sprintf("doc %s (version %d, %s, %s)", path, version, t.Doc.Type, answer.Size(int(t.Doc.Size)))
	default:
		is = fmt.Sprintf("note %s (version %d, %s)", path, version, answer.Lines(lines))
	}
	if out == nil {
		out = []answer.Call{call()}
	}
	return is, out, nil
}

// describeTable is a table or a row: the record calls that read it.
func describeTable(ctx context.Context, tx *workspace.Tx, t refs.Target) (string, []answer.Call, error) {
	is := "table " + t.Table
	calls := []answer.Call{answer.C("record", "describe", "table", t.Table), answer.C("record", "sql", "sql", refs.TableSelect(t.Table))}
	if t.What == refs.Row {
		key, err := refs.RowKey(ctx, tx.Conn, t.Table)
		if err != nil {
			return "", nil, err
		}
		calls = []answer.Call{answer.C("record", "sql", "sql", refs.RowSelect(t.Table, key, t.RowID))}
		there, err := rowExists(ctx, tx, t.Table, key, t.RowID)
		if err != nil {
			return "", nil, err
		}
		// The query is given either way: the read is the fresh fetch, and
		// a row that is absent now may be there when it is sent.
		if there {
			is = fmt.Sprintf("one row of table %s, identified by %s: there now (the read is the fresh fetch, so this can go stale)", t.Table, key)
		} else {
			is = fmt.Sprintf("one row of table %s, identified by %s: no row of %s with %s %s now (the read is the fresh fetch, so this can change)", t.Table, key, t.Table, key, t.RowID)
		}
	}
	return is, calls, nil
}

func rowExists(ctx context.Context, tx *workspace.Tx, table, key, rowID string) (bool, error) {
	if key == "rowid" {
		has, err := refs.HasRowid(ctx, tx.Conn, table)
		if err != nil || !has {
			return false, err
		}
	}
	return refs.RowExists(ctx, tx.Conn, table, key, rowID)
}
