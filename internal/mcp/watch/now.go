package watch

import (
	"context"
	"fmt"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/roster"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

var nowOp = verb.Op{
	Name:    "now",
	Summary: "What is happening right now: who was active in the last 15 minutes (since= to widen), what each touched, anything refused.",
	Args:    []verb.Arg{argSince},
	Rank:    rank,
	Build: func(args verb.Args) (verb.Work, error) {
		spec, err := readFilter(args)
		if err != nil {
			return verb.Work{}, err
		}
		return verb.Work{Target: "watch", Run: func(ctx context.Context, tx *workspace.Tx) (answer.Answer, error) {
			return now(ctx, tx, spec)
		}}, nil
	},
}

func now(ctx context.Context, tx *workspace.Tx, spec filterSpec) (answer.Answer, error) {
	people, err := roster.Load(ctx, tx)
	if err != nil {
		return answer.Answer{}, err
	}
	f, ref, err := spec.resolve(ctx, tx, people, "15m")
	if err != nil || ref != nil {
		return answer.Answer{Refusal: ref}, err
	}
	c := f.cond()
	bots, err := tallyByBot(ctx, tx.Conn, c)
	if err != nil {
		return answer.Answer{}, err
	}
	touched, err := topTargets(ctx, tx, c, 3)
	if err != nil {
		return answer.Answer{}, err
	}
	var all tally
	for _, bt := range bots {
		all.addUp(bt.tally)
	}
	tx.Count(obs.Counts{RowsReturned: int64(min(len(bots), MaxList))})

	var b strings.Builder
	fmt.Fprintf(&b, "watch op=now: %s active · %s · %s refused · %s", count(int64(len(bots)), "caller"), count(all.Calls, "call"),
		num(all.Refusals), f.window(tx.Now))
	if len(bots) == 0 {
		b.WriteString("\n  nobody has made a recorded call in this window")
	}
	var next []answer.Call
	for i, bt := range bots {
		if i == MaxList {
			fmt.Fprintf(&b, "\n  … %d more callers: watch op=stats since=15m", len(bots)-MaxList)
			break
		}
		name := nameOf(people, bt.ID)
		fmt.Fprintf(&b, "\n  %s%s · last %s", answer.Pad(name, 14), bt.short(), ago(tx.Now, bt.Last))
		if ts := touched[bt.ID]; len(ts) > 0 {
			b.WriteString("\n      touched: " + strings.Join(ts, ", "))
		}
		if bt.ID != "" && len(next) < 2 {
			next = append(next, answer.C("watch", "bot", "bot", "@"+name))
		}
	}
	b.WriteString("\n  " + readRowsNote)
	if all.Refusals > 0 {
		next = append(next, answer.C("watch", "refusals", "since", f.from.UTC().Format("2006-01-02T15:04")))
	}
	next = append(next, answer.C("watch", "log", f.pairs()...))
	return answer.Answer{Body: b.String(), Next: next}, nil
}

// topTargets is, per caller, its most touched targets with their counts:
// "ops/runbook (12)".
func topTargets(ctx context.Context, tx *workspace.Tx, c cond, n int) (map[string][]string, error) {
	c = c.with("target <> ''")
	rows, err := tx.Conn.QueryContext(ctx,
		`SELECT coalesce(principal_id, ''), target, count(*) FROM v_log`+c.where()+` GROUP BY 1, 2 ORDER BY 1, 3 DESC, 2`, c.args...)
	if err != nil {
		return nil, obs.E(obs.Internal, "count targets", err)
	}
	defer rows.Close()
	out := map[string][]string{}
	more := map[string]int{}
	for rows.Next() {
		var who, target string
		var k int64
		if err := rows.Scan(&who, &target, &k); err != nil {
			return nil, obs.E(obs.Internal, "read targets", err)
		}
		if len(out[who]) < n {
			out[who] = append(out[who], fmt.Sprintf("%s (%s)", answer.Clip(target, 40), num(k)))
		} else {
			more[who]++
		}
	}
	for who, m := range more {
		out[who] = append(out[who], fmt.Sprintf("and %d more", m))
	}
	return out, rows.Err()
}
