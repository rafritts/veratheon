package logread

import (
	"context"
	"fmt"
	"strings"
	"time"
)

// Trace prints every line carrying one request id, across all inputs, as a
// timeline with offsets from the first line and each call's storage
// timings. It reads all of history unless --since is given.
func (o *Options) Trace(ctx context.Context, requestID string) error {
	since, span, err := o.window("all")
	if err != nil {
		return err
	}
	var first, last time.Time
	var n int
	var services set
	var final *Line
	st, err := o.scan(ctx, since, []byte(requestID), func(l *Line) bool {
		if l.Str("request_id") != requestID {
			return true
		}
		n++
		services.add(l.Service())
		if l.IsCall() {
			c := *l
			final = &c
		}
		if o.JSON {
			o.raw(l)
			return true
		}
		if n == 1 {
			first = l.Time
			_, _ = fmt.Fprintf(o.Out, "trace %s\n", requestID)
		}
		last = l.Time
		off := fmt.Sprintf("+%s", ms(l.Time.Sub(first)))
		switch {
		case l.IsCall():
			_, _ = fmt.Fprintf(o.Out, "%-9s %s  %-10s call   %s  %s %s  %s\n", off, clock(l.Time), l.Service(),
				what(l), dash(l.Str("outcome")), dash(l.Str("code")), ms(l.Duration()))
			ident := []string{"door=" + dash(l.Str("door")), "caller=" + dash(l.Str("caller_kind")),
				"rank=" + dash(l.Str("rank")), "workspace=" + dash(l.Str("workspace"))}
			_, _ = fmt.Fprintf(o.Out, "%-9s   %s\n", "", strings.Join(ident, "  "))
			_, _ = fmt.Fprintf(o.Out, "%-9s   storage: %s\n", "", breakdown(l, true))
			if c := counts(l); c != "" {
				_, _ = fmt.Fprintf(o.Out, "%-9s   sizes:   %s\n", "", c)
			}
		case l.Event() == "error":
			_, _ = fmt.Fprintf(o.Out, "%-9s ", off)
			o.writeError(o.Out, l)
		default:
			_, _ = fmt.Fprintf(o.Out, "%-9s %s\n", off, eventRow(l))
		}
		return true
	})
	if err != nil {
		return err
	}
	if n == 0 {
		o.summary(st, fmt.Sprintf("no lines carry request id %s %s", requestID, span))
		return nil
	}
	text := fmt.Sprintf("%s: %s across %s over %s", requestID, plural(n, "line", "lines"),
		services.String(), ms(last.Sub(first)))
	if final != nil {
		text += fmt.Sprintf("; outcome %s", dash(final.Str("outcome")))
		if c := final.Str("code"); c != "" && c != "ok" {
			text += " (" + c + ")"
		}
	} else {
		text += "; no call line (the request may still be running, or died before finishing)"
	}
	o.summary(st, text)
	return nil
}

func counts(l *Line) string {
	var out []string
	for _, k := range []string{"rows_returned", "rows_changed", "bytes"} {
		if n := l.Int(k); n > 0 {
			out = append(out, fmt.Sprintf("%s %d", strings.ReplaceAll(k, "_", " "), n))
		}
	}
	return strings.Join(out, "  ")
}

// raw passes a matching line through unchanged.
func (o *Options) raw(l *Line) {
	_, _ = o.Out.Write(l.Raw)
	_, _ = o.Out.Write([]byte{'\n'})
}
