package logread

import (
	"context"
	"fmt"
)

// Errors prints every error-level line and every failed call, oldest first.
func (o *Options) Errors(ctx context.Context) error {
	since, span, err := o.window("15m")
	if err != nil {
		return err
	}
	var lines, calls int
	var services, codes set
	st, err := o.scan(ctx, since, nil, func(l *Line) bool {
		if !l.IsProblem() || !o.match(l) {
			return true
		}
		services.add(l.Service())
		codes.add(l.Str("code"))
		if l.IsCall() {
			calls++
		} else {
			lines++
		}
		if o.JSON {
			o.raw(l)
			return true
		}
		if l.IsCall() {
			_, _ = fmt.Fprintf(o.Out, "%s  FAILED CALL\n", callRow(l))
		} else if l.Event() == "error" {
			o.writeError(o.Out, l)
		} else {
			_, _ = fmt.Fprintln(o.Out, eventRow(l))
		}
		return true
	})
	if err != nil {
		return err
	}
	n := lines + calls
	if n == 0 {
		o.summary(st, "no errors "+span)
		return nil
	}
	text := fmt.Sprintf("%s (%s, %s) %s across %s; %s",
		plural(n, "error", "errors"), plural(lines, "error line", "error lines"),
		plural(calls, "failed call", "failed calls"), span, services.String(),
		plural(codes.Len(), "distinct code", "distinct codes"))
	if codes.Len() > 0 {
		text += ": " + codes.String()
	}
	o.summary(st, text)
	return nil
}
