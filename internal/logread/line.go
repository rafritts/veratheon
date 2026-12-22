// Package logread reads Veratheon's JSON log lines (the app, the web server
// and the browser all write the same shape) and answers "what just went
// wrong?". It backs cmd/vthlog. It prints plain text to a writer and never
// writes log lines of its own.
package logread

import (
	"bytes"
	"encoding/json"
	"strconv"
	"strings"
	"time"
)

// Line is one decoded log line.
type Line struct {
	Raw    []byte // the log line itself, without any envelope it arrived in
	Fields map[string]any
	Time   time.Time
	Source string // display name of the input it came from
}

// Str returns a field as text, "" when absent.
func (l *Line) Str(key string) string {
	switch v := l.Fields[key].(type) {
	case nil:
		return ""
	case string:
		return v
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(v)
	default:
		b, _ := json.Marshal(v)
		return string(b)
	}
}

// Int returns a numeric field, 0 when absent or not a number.
func (l *Line) Int(key string) int64 {
	switch v := l.Fields[key].(type) {
	case float64:
		return int64(v)
	case string:
		n, _ := strconv.ParseInt(v, 10, 64)
		return n
	}
	return 0
}

// Bool returns a boolean field, false when absent.
func (l *Line) Bool(key string) bool {
	b, _ := l.Fields[key].(bool)
	return b
}

// Service is the writing service, falling back to the input's name.
func (l *Line) Service() string {
	if s := l.Str("service"); s != "" {
		return s
	}
	return l.Source
}

// Event is the line's event name. "msg" covers writers that did not rename
// it.
func (l *Line) Event() string {
	if e := l.Str("event"); e != "" {
		return e
	}
	return l.Str("msg")
}

// IsCall reports whether this is the one-per-request "call" line.
func (l *Line) IsCall() bool { return l.Event() == "call" }

// IsErrorLevel accepts slog's "ERROR" (and "ERROR+n"), lower-case level
// names, and numeric levels where 50 and up is an error.
func (l *Line) IsErrorLevel() bool {
	switch v := l.Fields["level"].(type) {
	case string:
		s := strings.ToLower(v)
		return strings.HasPrefix(s, "error") || s == "fatal" || s == "panic"
	case float64:
		return v >= 50
	}
	return false
}

// Failed reports whether this is a call line whose outcome is "failed".
func (l *Line) Failed() bool { return l.IsCall() && l.Str("outcome") == "failed" }

// IsProblem is what the errors command shows.
func (l *Line) IsProblem() bool { return l.IsErrorLevel() || l.Failed() }

// Duration is the call's duration_ms as a duration.
func (l *Line) Duration() time.Duration {
	return time.Duration(l.Int("duration_ms")) * time.Millisecond
}

// parse decodes one input line. ok is false for blank lines and lines that
// are not a JSON object. A line wrapped in an envelope whose "message" field
// holds the real line (as `fly logs --json` does) is unwrapped.
func parse(b []byte, source string) (Line, bool) {
	b = bytes.TrimSpace(b)
	if len(b) == 0 || b[0] != '{' {
		return Line{}, false
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		return Line{}, false
	}
	raw := b
	outer := m
	if _, has := m["event"]; !has {
		switch msg := m["message"].(type) {
		case string:
			inner := bytes.TrimSpace([]byte(msg))
			var im map[string]any
			if len(inner) == 0 || inner[0] != '{' || json.Unmarshal(inner, &im) != nil {
				// An envelope around a plain-text line: not one of ours.
				return Line{}, false
			}
			m, raw = im, inner
		case map[string]any:
			if enc, err := json.Marshal(msg); err == nil {
				m, raw = msg, enc
			}
		}
	}
	t := timeOf(m)
	if t.IsZero() {
		t = timeOf(outer)
	}
	return Line{Raw: raw, Fields: m, Time: t, Source: source}, true
}

func timeOf(m map[string]any) time.Time {
	for _, k := range []string{"time", "timestamp", "ts"} {
		switch v := m[k].(type) {
		case string:
			if t, err := time.Parse(time.RFC3339Nano, v); err == nil {
				return t
			}
		case float64:
			if v > 1e12 {
				return time.UnixMilli(int64(v))
			}
			if v > 0 {
				return time.Unix(int64(v), int64((v-float64(int64(v)))*1e9))
			}
		}
	}
	return time.Time{}
}
