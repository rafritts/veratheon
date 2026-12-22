package logread

import (
	"context"
	"fmt"
	"math"
	"sort"
	"text/tabwriter"
	"time"
)

var outcomes = []string{"ok", "refused", "retry", "invalid", "failed"}

type opStats struct {
	byOutcome map[string]int
	took      []time.Duration
}

// Stats prints call counts by verb/op and outcome, p50/p95/max duration,
// and refusals by code. --json is not meaningful here and is ignored.
func (o *Options) Stats(ctx context.Context) error {
	since, span, err := o.window("1h")
	if err != nil {
		return err
	}
	o.JSON = false
	ops := map[string]*opStats{}
	refusals := map[string]int{}
	totals := map[string]int{}
	var services set
	n := 0
	st, err := o.scan(ctx, since, nil, func(l *Line) bool {
		if !l.IsCall() || !o.match(l) {
			return true
		}
		n++
		services.add(l.Service())
		key := what(l)
		s := ops[key]
		if s == nil {
			s = &opStats{byOutcome: map[string]int{}}
			ops[key] = s
		}
		out := l.Str("outcome")
		s.byOutcome[out]++
		totals[out]++
		s.took = append(s.took, l.Duration())
		if out == "refused" {
			refusals[l.Str("code")]++
		}
		return true
	})
	if err != nil {
		return err
	}
	if n == 0 {
		o.summary(st, "no calls "+span+o.filters())
		return nil
	}
	tw := tabwriter.NewWriter(o.Out, 0, 0, 2, ' ', 0)
	_, _ = fmt.Fprintln(tw, "verb.op\tcalls\tok\trefused\tretry\tinvalid\tfailed\tp50\tp95\tmax")
	keys := make([]string, 0, len(ops))
	for k := range ops {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		s := ops[k]
		sort.Slice(s.took, func(i, j int) bool { return s.took[i] < s.took[j] })
		_, _ = fmt.Fprintf(tw, "%s\t%d", k, len(s.took))
		for _, out := range outcomes {
			_, _ = fmt.Fprintf(tw, "\t%d", s.byOutcome[out])
		}
		_, _ = fmt.Fprintf(tw, "\t%s\t%s\t%s\n", ms(pct(s.took, 0.50)), ms(pct(s.took, 0.95)), ms(s.took[len(s.took)-1]))
	}
	_ = tw.Flush()
	if len(refusals) > 0 {
		_, _ = fmt.Fprintln(o.Out, "\nrefusals by code:")
		codes := make([]string, 0, len(refusals))
		for c := range refusals {
			codes = append(codes, c)
		}
		sort.Slice(codes, func(i, j int) bool {
			return refusals[codes[i]] > refusals[codes[j]] || (refusals[codes[i]] == refusals[codes[j]] && codes[i] < codes[j])
		})
		for _, c := range codes {
			_, _ = fmt.Fprintf(o.Out, "  %-20s %d\n", dash(c), refusals[c])
		}
	}
	text := fmt.Sprintf("%s %s%s across %s;", plural(n, "call", "calls"), span, o.filters(), services.String())
	for _, out := range outcomes {
		if totals[out] > 0 {
			text += fmt.Sprintf(" %s %d", out, totals[out])
		}
	}
	o.summary(st, text)
	return nil
}

// pct is the nearest-rank percentile of sorted durations.
func pct(sorted []time.Duration, q float64) time.Duration {
	i := int(math.Ceil(q*float64(len(sorted)))) - 1
	return sorted[max(i, 0)]
}
