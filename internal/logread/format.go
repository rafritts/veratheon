package logread

import (
	"fmt"
	"io"
	"sort"
	"strings"
	"time"
)

// clock is the time column. Local time, because the reader is a person or
// an agent on this machine.
func clock(t time.Time) string {
	if t.IsZero() {
		return "--.-- --:--:--.---"
	}
	return t.Local().Format("01-02 15:04:05.000")
}

func ms(d time.Duration) string {
	if d >= 10*time.Second {
		return fmt.Sprintf("%.1fs", d.Seconds())
	}
	return fmt.Sprintf("%dms", d.Milliseconds())
}

// span prints a threshold the way it was typed: "2s", "1h", not "1h0m0s".
func span(d time.Duration) string {
	s := d.String()
	if strings.HasSuffix(s, "m0s") {
		s = s[:len(s)-2]
	}
	if strings.HasSuffix(s, "h0m") {
		s = s[:len(s)-2]
	}
	return s
}

func dash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

// what names the call: verb.op, or the web's path when it has no verb.
func what(l *Line) string {
	v, op := l.Str("verb"), l.Str("op")
	switch {
	case v != "" && op != "":
		return v + "." + op
	case v != "":
		return v
	}
	if p := l.Str("path"); p != "" {
		return strings.TrimSpace(l.Str("method") + " " + p)
	}
	return "-"
}

// callRow is one call on one line, with its storage breakdown.
func callRow(l *Line) string {
	row := callHead(l)
	if b := breakdown(l, false); b != "" {
		row += "  " + b
	}
	return row
}

// callHead is callRow without the storage breakdown.
func callHead(l *Line) string {
	row := fmt.Sprintf("%s  %-10s %-22s %-14s %-20s %-8s %-18s %7s",
		clock(l.Time), l.Service(), dash(l.Str("request_id")), dash(l.Str("workspace")),
		what(l), dash(l.Str("outcome")), dash(l.Str("code")), ms(l.Duration()))
	return strings.TrimRight(row, " ")
}

// breakdown is where a call's time went in storage. With all, zero parts and
// the unaccounted remainder are shown too.
func breakdown(l *Line, all bool) string {
	parts := []struct {
		name string
		key  string
	}{{"lock wait", "lock_wait_ms"}, {"pull", "pull_ms"}, {"apply", "apply_ms"}, {"push", "push_ms"}}
	var out []string
	var sum int64
	for _, p := range parts {
		n := l.Int(p.key)
		sum += n
		if n > 0 || all {
			out = append(out, fmt.Sprintf("%s %dms", p.name, n))
		}
	}
	if all {
		if other := l.Int("duration_ms") - sum; other > 0 {
			out = append(out, fmt.Sprintf("other %dms", other))
		}
	}
	if n := l.Int("push_refusals"); n > 0 || all {
		out = append(out, fmt.Sprintf("refusals %d", n))
	}
	if l.Bool("lock_skipped") {
		out = append(out, "lock skipped")
	}
	return strings.Join(out, "  ")
}

// common fields are shown in their own columns, never in the key=value tail.
var common = map[string]bool{
	"time": true, "level": true, "service": true, "version": true, "machine": true,
	"event": true, "msg": true, "request_id": true, "workspace": true,
}

// eventRow is any non-call line: its event and its other fields, sorted.
func eventRow(l *Line) string {
	var keys []string
	for k := range l.Fields {
		if !common[k] {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	var kv []string
	for _, k := range keys {
		v := l.Str(k)
		if len(v) > 80 {
			v = v[:77] + "..."
		}
		kv = append(kv, k+"="+strings.ReplaceAll(v, "\n", `\n`))
	}
	row := fmt.Sprintf("%s  %-10s %-22s %-6s %s  %s", clock(l.Time), l.Service(),
		dash(l.Str("request_id")), levelTag(l), dash(l.Event()), strings.Join(kv, " "))
	return strings.TrimRight(row, " ")
}

func levelTag(l *Line) string {
	if l.IsErrorLevel() {
		return "ERROR"
	}
	return strings.ToLower(dash(l.Str("level")))
}

// writeError prints an error line: code, what, the cause chain, and the
// stack trimmed to this module's frames unless full.
func (o *Options) writeError(w io.Writer, l *Line) {
	_, _ = fmt.Fprintf(w, "%s  %-10s ERROR  %s  what=%q  request=%s  workspace=%s\n",
		clock(l.Time), l.Service(), dash(l.Str("code")), l.Str("what"),
		dash(l.Str("request_id")), dash(l.Str("workspace")))
	if e := l.Str("err"); e != "" {
		for i, part := range strings.Split(e, ": ") {
			label := "    cause  "
			if i > 0 {
				label = "           " + strings.Repeat("  ", i-1) + "<- "
			}
			_, _ = fmt.Fprintf(w, "%s%s\n", label, part)
		}
	}
	frames, hidden := o.trimStack(l.Str("stack"))
	for i, f := range frames {
		label := "    stack  "
		if i > 0 {
			label = "           "
		}
		_, _ = fmt.Fprintf(w, "%s%s\n", label, f)
	}
	if hidden > 0 {
		_, _ = fmt.Fprintf(w, "           (%d frames outside this module; --full shows them)\n", hidden)
	}
}

// trimStack keeps the frames worth reading. A Go frame ("func file:line")
// is kept when it is in this module or a main package; any other frame (a
// JavaScript stack from the web) is kept unless it is in node_modules or
// node's own code. If nothing survives, the whole stack is shown.
func (o *Options) trimStack(stack string) ([]string, int) {
	var all []string
	for _, f := range strings.Split(strings.TrimSpace(stack), "\n") {
		if f = strings.TrimSpace(f); f != "" {
			all = append(all, o.shortenFrame(f))
		}
	}
	if o.Full {
		return all, 0
	}
	var keep []string
	for _, f := range all {
		if o.ownFrame(f) {
			keep = append(keep, f)
		}
	}
	if len(keep) == 0 {
		return all, 0
	}
	return keep, len(all) - len(keep)
}

func (o *Options) ownFrame(f string) bool {
	fn, _, isGo := strings.Cut(f, " ")
	if isGo && strings.Contains(fn, ".") && !strings.HasPrefix(fn, "at") {
		return (o.Module != "" && strings.HasPrefix(fn, o.Module)) || strings.HasPrefix(fn, "main.")
	}
	return !strings.Contains(f, "node_modules") && !strings.Contains(f, "node:")
}

// shortenFrame drops the repo root from file paths.
func (o *Options) shortenFrame(f string) string {
	if o.Root != "" {
		f = strings.ReplaceAll(f, o.Root+"/", "")
	}
	return f
}

// header prints which inputs are missing or unreadable, before any results.
func (o *Options) header(st *readStats) {
	w := o.Out
	if o.JSON {
		w = o.ErrOut
	}
	for _, m := range st.Missing {
		_, _ = fmt.Fprintf(w, "missing: %s (skipped)\n", m)
	}
	for _, b := range st.Broken {
		_, _ = fmt.Fprintf(w, "unreadable: %s (skipped)\n", b)
	}
}

// summary prints the closing line, with what was read and skipped. In JSON
// mode it goes to stderr so stdout stays pure JSON lines.
func (o *Options) summary(st *readStats, text string) {
	w := o.Out
	if o.JSON {
		w = o.ErrOut
	}
	var notes []string
	if len(st.Read) == 0 {
		notes = append(notes, "no log input could be read")
	} else {
		notes = append(notes, "read "+strings.Join(st.Read, ", "))
	}
	if len(st.Missing) > 0 {
		notes = append(notes, "missing "+strings.Join(st.Missing, ", "))
	}
	if st.Skipped > 0 {
		notes = append(notes, fmt.Sprintf("skipped %d non-JSON lines", st.Skipped))
	}
	_, _ = fmt.Fprintf(w, "%s (%s)\n", text, strings.Join(notes, "; "))
}

// set is an insertion-ordered set of names, for "across app, web".
type set struct {
	seen  map[string]bool
	order []string
}

func (s *set) add(v string) {
	if v == "" {
		return
	}
	if s.seen == nil {
		s.seen = map[string]bool{}
	}
	if !s.seen[v] {
		s.seen[v] = true
		s.order = append(s.order, v)
	}
}

func (s *set) String() string { return strings.Join(s.order, ", ") }
func (s *set) Len() int       { return len(s.order) }

func plural(n int, one, many string) string {
	if n == 1 {
		return fmt.Sprintf("%d %s", n, one)
	}
	return fmt.Sprintf("%d %s", n, many)
}
