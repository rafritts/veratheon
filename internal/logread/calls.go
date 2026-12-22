package logread

import (
	"context"
	"fmt"
)

// Calls prints the last -n call lines, oldest first. Only those n lines are
// held while reading.
func (o *Options) Calls(ctx context.Context) error {
	since, span, err := o.window("1h")
	if err != nil {
		return err
	}
	n := max(o.N, 1)
	ring := make([]Line, 0, n)
	total := 0
	st, err := o.scan(ctx, since, nil, func(l *Line) bool {
		if !l.IsCall() || !o.match(l) {
			return true
		}
		if len(ring) < n {
			ring = append(ring, *l)
		} else {
			ring[total%n] = *l
		}
		total++
		return true
	})
	if err != nil {
		return err
	}
	if total == 0 {
		o.summary(st, "no calls "+span+o.filters())
		return nil
	}
	start := 0
	if total > n {
		start = total % n
	}
	if !o.JSON {
		_, _ = fmt.Fprintf(o.Out, "%-18s  %-10s %-22s %-14s %-20s %-8s %-18s %7s  %s\n",
			"time", "service", "request_id", "workspace", "verb.op", "outcome", "code", "took", "storage")
	}
	for i := range ring {
		l := &ring[(start+i)%len(ring)]
		if o.JSON {
			o.raw(l)
		} else {
			_, _ = fmt.Fprintln(o.Out, callRow(l))
		}
	}
	o.summary(st, fmt.Sprintf("showing the last %d of %s %s%s", len(ring), plural(total, "call", "calls"), span, o.filters()))
	return nil
}
