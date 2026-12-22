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

var statsOp = verb.Op{
	Name:    "stats",
	Summary: "Request counts in total and by bot: calls, reads, writes, refusals, overrides, rows, answer sizes, durations, busiest hours. Exact, across folded days.",
	Args:    filterArgs,
	Rank:    rank,
	Build: func(args verb.Args) (verb.Work, error) {
		spec, err := readFilter(args)
		if err != nil {
			return verb.Work{}, err
		}
		return verb.Work{Target: "watch", Run: func(ctx context.Context, tx *workspace.Tx) (answer.Answer, error) {
			return stats(ctx, tx, spec)
		}}, nil
	},
}

func stats(ctx context.Context, tx *workspace.Tx, spec filterSpec) (answer.Answer, error) {
	people, err := roster.Load(ctx, tx)
	if err != nil {
		return answer.Answer{}, err
	}
	f, ref, err := spec.resolve(ctx, tx, people, "")
	if err != nil || ref != nil {
		return answer.Answer{Refusal: ref}, err
	}
	s, err := countAll(ctx, tx, f)
	if err != nil {
		return answer.Answer{}, err
	}
	t := s.total
	tx.Count(obs.Counts{RowsReturned: int64(min(len(s.bots), MaxList))})

	var b strings.Builder
	fmt.Fprintf(&b, "watch op=stats: %s by %s · %s", count(t.Calls, "call"), count(int64(len(s.bots)), "caller"), f.window(tx.Now))
	if n := f.narrowed(); n != "" {
		b.WriteString("\n  filtered to: " + n)
	}
	b.WriteString("\n  " + s.foldNote())
	fmt.Fprintf(&b, "\n  reads %s · writes %s · dry runs %s · refused %s · failed %s · invalid %s · retried %s · overrides %s",
		num(t.Reads), num(t.Writes), num(t.DryRuns), num(t.Refusals), num(t.Failures), num(t.Invalid), num(t.Retries), num(t.Overrides))
	fmt.Fprintf(&b, "\n  rows changed %s · rows returned %s", num(t.RowsChanged), num(t.RowsReturned))
	if t.Calls > 0 {
		fmt.Fprintf(&b, "\n  answers: %s in all, %s per call on average (rounded down)", size(t.AnswerBytes), size(t.AnswerBytes/t.Calls))
		fmt.Fprintf(&b, "\n  duration: %s per call on average (rounded down), slowest %s", ms(t.DurationTotal/t.Calls), ms(t.DurationMax))
	}
	if s.detail.Calls > 0 {
		fmt.Fprintf(&b, "; median %s (from the detail)", ms(s.median))
		hours := make([]string, len(s.hours))
		for i, h := range s.hours {
			hours[i] = fmt.Sprintf("%s:00 %s", h.hour, count(h.n, "call"))
		}
		b.WriteString("\n  busiest hours (UTC, from the detail): " + strings.Join(hours, " · "))
	}
	if len(s.bots) > 0 {
		fmt.Fprintf(&b, "\n  by caller (%s), busiest first:", ofTotal(min(len(s.bots), MaxList), len(s.bots)))
	}
	var next []answer.Call
	for i, bt := range s.bots {
		if i == MaxList {
			fmt.Fprintf(&b, "\n    … %d quieter callers: narrow with bot= or group=", len(s.bots)-MaxList)
			break
		}
		name := nameOf(people, bt.ID)
		line := answer.Pad(name, 14) + bt.short()
		if bt.RowsChanged > 0 {
			line += " · " + count(bt.RowsChanged, "row") + " changed"
		}
		if !bt.Last.IsZero() {
			line += " · last call " + ago(tx.Now, bt.Last)
		}
		b.WriteString("\n    " + line)
		if bt.ID != "" && f.bot == nil && len(next) < 2 {
			next = append(next, answer.C("watch", "bot", "bot", "@"+name))
		}
	}
	next = append(next, answer.C("watch", "log", f.pairs()...), answer.C("watch", "refusals", f.pairs()...))
	return answer.Answer{Body: b.String(), Next: next}, nil
}

// counted is what stats counts: the detail kept in v_log, the days folded
// into v_log_daily, and their sum, in total and per caller.
type counted struct {
	detail, folded, total tally
	foldedDays            int64
	foldedFrom, foldedTo  string // UTC days
	foldedSkipped         bool   // a verb, target or outcome filter left the folded days out
	bots                  []botTally
	median                int64
	hours                 []hourCount
}

type hourCount struct {
	hour string
	n    int64
}

func countAll(ctx context.Context, tx *workspace.Tx, f filter) (counted, error) {
	var s counted
	c := f.cond()
	byBot, err := tallyByBot(ctx, tx.Conn, c)
	if err != nil {
		return s, err
	}
	merged := map[string]*botTally{}
	for i := range byBot {
		merged[byBot[i].ID] = &byBot[i]
		s.detail.addUp(byBot[i].tally)
	}
	s.total = s.detail
	if f.spec.verb != "" || f.spec.target != "" || f.spec.outcome != "" {
		s.foldedSkipped = true
	} else {
		dc := f.dailyCond()
		if err := tx.Conn.QueryRowContext(ctx, `SELECT `+dailyCols+`, count(DISTINCT day), coalesce(min(day), ''), coalesce(max(day), '') FROM v_log_daily`+dc.where(), dc.args...).
			Scan(append(s.folded.dest(), &s.foldedDays, &s.foldedFrom, &s.foldedTo)...); err != nil {
			return s, obs.E(obs.Internal, "count folded days", err)
		}
		s.total.addUp(s.folded)
		if err := foldedByBot(ctx, tx, dc, merged); err != nil {
			return s, err
		}
	}
	for _, b := range merged {
		s.bots = append(s.bots, *b)
	}
	sortBusiest(s.bots)
	if s.detail.Calls > 0 {
		if s.median, err = median(ctx, tx, c, s.detail.Calls); err != nil {
			return s, err
		}
		if s.hours, err = busiestHours(ctx, tx, c); err != nil {
			return s, err
		}
	}
	return s, nil
}

func foldedByBot(ctx context.Context, tx *workspace.Tx, dc cond, merged map[string]*botTally) error {
	rows, err := tx.Conn.QueryContext(ctx, `SELECT principal_id, `+dailyCols+` FROM v_log_daily`+dc.where()+` GROUP BY 1`, dc.args...)
	if err != nil {
		return obs.E(obs.Internal, "count folded days by bot", err)
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var t tally
		if err := rows.Scan(append([]any{&id}, t.dest()...)...); err != nil {
			return obs.E(obs.Internal, "read folded counts", err)
		}
		if b, ok := merged[id]; ok {
			b.addUp(t)
		} else {
			merged[id] = &botTally{ID: id, tally: t}
		}
	}
	return rows.Err()
}

func busiestHours(ctx context.Context, tx *workspace.Tx, c cond) ([]hourCount, error) {
	rows, err := tx.Conn.QueryContext(ctx,
		`SELECT substr(at, 12, 2), count(*) FROM v_log`+c.where()+` GROUP BY 1 ORDER BY 2 DESC, 1 LIMIT 3`, c.args...)
	if err != nil {
		return nil, obs.E(obs.Internal, "count calls by hour", err)
	}
	defer rows.Close()
	var out []hourCount
	for rows.Next() {
		var h hourCount
		if err := rows.Scan(&h.hour, &h.n); err != nil {
			return nil, obs.E(obs.Internal, "read calls by hour", err)
		}
		out = append(out, h)
	}
	return out, rows.Err()
}

// dailyCond is the filter over v_log_daily: callers, and the window by
// day. A folded day is counted whole when since or until falls inside it.
func (f filter) dailyCond() cond {
	var c cond
	if f.bot != nil {
		c.add("principal_id = ?", f.bot.ID)
	}
	if f.members != nil {
		c.in("principal_id", f.members)
	}
	if !f.from.IsZero() {
		c.add("day >= ?", f.from.UTC().Format("2006-01-02"))
	}
	if !f.to.IsZero() {
		c.add("day <= ?", f.to.UTC().Format("2006-01-02"))
	}
	return c
}

// foldNote says where the figures come from.
func (s counted) foldNote() string {
	switch {
	case s.foldedSkipped:
		return "from the detail kept for 90 days only: folded days keep no verb, target or outcome"
	case s.foldedDays == 0:
		return "all from the detail (v_log); nothing in this window is folded yet"
	}
	return fmt.Sprintf("%s from the detail, %s from %s folded into daily totals (%s to %s, whole days)",
		count(s.detail.Calls, "call"), num(s.folded.Calls), count(s.foldedDays, "day"), s.foldedFrom, s.foldedTo)
}

// median is the median duration of the calls c matches, from a count per
// duration: durations are whole milliseconds and few distinct, so this
// needs no sort of the rows themselves.
func median(ctx context.Context, tx *workspace.Tx, c cond, n int64) (int64, error) {
	rows, err := tx.Conn.QueryContext(ctx, `SELECT duration_ms, count(*) FROM v_log`+c.where()+` GROUP BY 1 ORDER BY 1`, c.args...)
	if err != nil {
		return 0, obs.E(obs.Internal, "count calls by duration", err)
	}
	defer rows.Close()
	var seen int64
	for rows.Next() {
		var d, k int64
		if err := rows.Scan(&d, &k); err != nil {
			return 0, obs.E(obs.Internal, "read calls by duration", err)
		}
		if seen += k; seen > (n-1)/2 {
			return d, nil
		}
	}
	return 0, rows.Err()
}
