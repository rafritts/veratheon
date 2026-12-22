package logread

import (
	"context"
	"fmt"
)

// Slow prints calls that took at least --over, each with where its time
// went: lock wait, pull, apply, push, and push refusals.
func (o *Options) Slow(ctx context.Context) error {
	since, window, err := o.window("1h")
	if err != nil {
		return err
	}
	var n int
	var slowest Line
	st, err := o.scan(ctx, since, nil, func(l *Line) bool {
		if !l.IsCall() || l.Duration() < o.Over || !o.match(l) {
			return true
		}
		n++
		if l.Duration() > slowest.Duration() {
			slowest = *l
		}
		if o.JSON {
			o.raw(l)
			return true
		}
		_, _ = fmt.Fprintln(o.Out, callHead(l))
		_, _ = fmt.Fprintf(o.Out, "    %s\n", breakdown(l, true))
		return true
	})
	if err != nil {
		return err
	}
	if n == 0 {
		o.summary(st, fmt.Sprintf("no calls over %s %s", span(o.Over), window))
		return nil
	}
	o.summary(st, fmt.Sprintf("%s over %s %s; slowest %s %s (%s)", plural(n, "call", "calls"),
		span(o.Over), window, what(&slowest), ms(slowest.Duration()), dash(slowest.Str("request_id"))))
	return nil
}

// match applies the --verb, --workspace, --outcome and --service filters.
func (o *Options) match(l *Line) bool {
	return (o.Verb == "" || l.Str("verb") == o.Verb) &&
		(o.Workspace == "" || l.Str("workspace") == o.Workspace) &&
		(o.Outcome == "" || l.Str("outcome") == o.Outcome) &&
		(o.Service == "" || l.Service() == o.Service) &&
		(o.Caller == "" || l.Str("caller_kind") == o.Caller)
}

// filters describes the active filters for summaries, "" when none.
func (o *Options) filters() string {
	var s string
	for _, f := range [][2]string{{"verb", o.Verb}, {"workspace", o.Workspace}, {"outcome", o.Outcome}, {"service", o.Service}, {"caller", o.Caller}} {
		if f[1] != "" {
			s += fmt.Sprintf(" %s=%s", f[0], f[1])
		}
	}
	if s == "" {
		return ""
	}
	return " with" + s
}
