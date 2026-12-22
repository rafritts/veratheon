package watch

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/roster"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

var refusalsOp = verb.Op{
	Name: "refusals",
	Summary: "Who is refused what by a Grant, a rank, a Rule or a cap, clustered, most first: what was missing and the call that would fix it. " +
		"A call refused because it could not run as sent (bad_request, not_found, conflict: bad arguments, rows that would not go in) is outcome=invalid, counted here and listed by watch op=log outcome=invalid. Default since=24h.",
	Args: []verb.Arg{argBot, argGroup, argVerb, argTarget, argSince, argUntil},
	Rank: rank,
	Build: func(args verb.Args) (verb.Work, error) {
		spec, err := readFilter(args)
		if err != nil {
			return verb.Work{}, err
		}
		return verb.Work{Target: "watch", Run: func(ctx context.Context, tx *workspace.Tx) (answer.Answer, error) {
			return refusals(ctx, tx, spec)
		}}, nil
	},
}

func refusals(ctx context.Context, tx *workspace.Tx, spec filterSpec) (answer.Answer, error) {
	people, err := roster.Load(ctx, tx)
	if err != nil {
		return answer.Answer{}, err
	}
	spec.outcome = "refused"
	f, ref, err := spec.resolve(ctx, tx, people, "24h")
	if err != nil || ref != nil {
		return answer.Answer{Refusal: ref}, err
	}
	cs, err := clustersOf(ctx, tx, f.cond())
	if err != nil {
		return answer.Answer{}, err
	}
	var total int64
	bots := map[string]bool{}
	for _, c := range cs {
		total += c.n
		bots[c.who] = true
	}
	tx.Count(obs.Counts{RowsReturned: int64(min(len(cs), MaxList))})

	var b strings.Builder
	fmt.Fprintf(&b, "watch op=refusals: %s in %s, %s · %s", count(total, "refusal"), count(int64(len(cs)), "cluster"),
		count(int64(len(bots)), "caller"), f.window(tx.Now))
	shown := f
	shown.spec.outcome = ""
	if n := shown.narrowed(); n != "" {
		b.WriteString("\n  filtered to: " + n)
	}
	invalid, err := invalidLine(ctx, tx, f)
	if err != nil {
		return answer.Answer{}, err
	}
	if len(cs) == 0 {
		b.WriteString("\n  no call was refused by a Grant, a rank, a Rule or a cap in this window")
		if invalid != "" {
			b.WriteString("\n  " + invalid)
		}
		return answer.Answer{Body: b.String(), Next: []answer.Call{answer.C("watch", "digest"), answer.C("desk", "list")}}, nil
	}
	fmt.Fprintf(&b, "\n  clusters (%s), most refused first:", ofTotal(min(len(cs), MaxList), len(cs)))
	var next []answer.Call
	for i, c := range cs {
		if i == MaxList {
			break
		}
		fx, err := c.explain(ctx, tx, people)
		if err != nil {
			return answer.Answer{}, err
		}
		b.WriteString("\n  " + c.line(people, tx.Now))
		for _, l := range fx.lines {
			b.WriteString("\n      " + l)
		}
		if fx.call != nil && len(next) < 2 {
			next = append(next, *fx.call)
		}
	}
	if len(cs) > MaxList {
		fmt.Fprintf(&b, "\n  … %d smaller clusters: narrow with bot= or target=, or watch op=log outcome=refused", len(cs)-MaxList)
	}
	if invalid != "" {
		b.WriteString("\n  " + invalid)
	}
	if top := cs[0]; top.who != "" {
		next = append(next, answer.C("watch", "bot", "bot", "@"+people.Name(top.who)))
	}
	next = append(next, answer.C("watch", "log", f.pairs()...), answer.C("desk", "list"))
	return answer.Answer{Body: b.String(), Next: next}, nil
}

// cluster is one caller refused the same thing for the same reason.
type cluster struct {
	who, code, missing string
	n                  int64
	first, last        time.Time
}

func clustersOf(ctx context.Context, tx *workspace.Tx, c cond) ([]cluster, error) {
	rows, err := tx.Conn.QueryContext(ctx,
		`SELECT coalesce(principal_id, ''), code, missing, count(*), min(at), max(at) FROM v_log`+c.where()+`
		 GROUP BY 1, 2, 3 ORDER BY 4 DESC, 6 DESC, 1, 3`, c.args...)
	if err != nil {
		return nil, obs.E(obs.Internal, "cluster refusals", err)
	}
	defer rows.Close()
	var out []cluster
	for rows.Next() {
		var x cluster
		var first, last string
		if err := rows.Scan(&x.who, &x.code, &x.missing, &x.n, &first, &last); err != nil {
			return nil, obs.E(obs.Internal, "read refusal cluster", err)
		}
		if x.first, err = store.ParseTime(first); err != nil {
			return nil, err
		}
		if x.last, err = store.ParseTime(last); err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

// line is "14× sales-bot refused write on finance/ (no_write_grant) · last
// 2 hours ago, first 20 hours ago".
func (c cluster) line(people *roster.People, now time.Time) string {
	what := c.missing
	if what == "" {
		what = "a call"
	}
	s := fmt.Sprintf("%s× %s refused %s (%s)", num(c.n), nameOf(people, c.who), answer.Clip(what, 70), c.code)
	if c.who == "" {
		s = fmt.Sprintf("%s× a call with no valid PAT refused (%s)", num(c.n), c.code)
	}
	if c.n == 1 || ago(now, c.first) == ago(now, c.last) {
		return s + " · " + ago(now, c.last)
	}
	return s + " · last " + ago(now, c.last) + ", first " + ago(now, c.first)
}

// invalidLine counts, in the same window and filters, the calls refused
// because they could not run as sent, which are not clusters of missing
// Grants or broken Rules but are refusals all the same; "" when none.
func invalidLine(ctx context.Context, tx *workspace.Tx, f filter) (string, error) {
	g := f
	g.spec.outcome = "invalid"
	c := g.cond()
	n, err := scalar(ctx, tx.Conn, "count invalid calls", `SELECT count(*) FROM v_log`+c.where(), c.args...)
	if err != nil || n == 0 {
		return "", err
	}
	return fmt.Sprintf("also refused as invalid (the call could not run as sent: bad arguments, rows that would not go in): %s · watch op=log outcome=invalid",
		count(n, "call")), nil
}
