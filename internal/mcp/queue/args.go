package queue

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/rafritts/veratheon-tyrant/internal/limits"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

// span reads 45m, 2h, 3d or a bare number of minutes.
func span(s string) (time.Duration, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, false
	}
	unit := time.Minute
	switch s[len(s)-1] {
	case 'm':
		s = s[:len(s)-1]
	case 'h':
		unit, s = time.Hour, s[:len(s)-1]
	case 'd':
		unit, s = 24*time.Hour, s[:len(s)-1]
	}
	n, err := strconv.Atoi(s)
	if err != nil || n <= 0 {
		return 0, false
	}
	return time.Duration(n) * unit, true
}

// leaseArg reads a lease: 45m, 2h or minutes, from 1 minute to 24 hours;
// 0 when not sent.
func leaseArg(args verb.Args, name string) (time.Duration, error) {
	v, ok := args[name]
	if !ok {
		return 0, nil
	}
	var s string
	switch x := v.(type) {
	case float64:
		s = strconv.Itoa(int(x))
	case string:
		s = x
	}
	d, ok := span(s)
	if !ok || d < limits.LeaseMinutesMin*time.Minute || d > limits.LeaseMinutesMax*time.Minute {
		return 0, obs.Ef(obs.BadRequest, nil, "argument %s must be a time such as 45m or 2h, from 1m to 24h", name)
	}
	return d, nil
}

// later is a time to wait for: an absolute time, or a span from the
// moment the call runs.
type later struct {
	at  time.Time
	in  time.Duration
	set bool
}

// from resolves it against now; the zero time when not set.
func (l later) from(now time.Time) time.Time {
	switch {
	case !l.set:
		return time.Time{}
	case l.in > 0:
		return now.Add(l.in)
	}
	return l.at
}

// laterArg reads not_before=: a time such as 2026-12-01T09:00:00Z, or a
// span such as 2h or 3d, at most not_before_days ahead.
func laterArg(args verb.Args, name string) (later, error) {
	s, err := args.String(name)
	if err != nil || s == "" {
		return later{}, err
	}
	return parseLater(name, s)
}

func parseLater(name, s string) (later, error) {
	bad := obs.Ef(obs.BadRequest, nil, "argument %s must be a time such as 2026-12-01T09:00:00Z or a span such as 2h or 3d, at most %d days ahead", name, limits.NotBeforeDays)
	if d, ok := span(s); ok {
		if d > limits.NotBeforeDays*24*time.Hour {
			return later{}, bad
		}
		return later{in: d, set: true}, nil
	}
	t, err := time.Parse(time.RFC3339, strings.TrimSpace(s))
	if err != nil {
		return later{}, bad
	}
	return later{at: t.UTC(), set: true}, nil
}

// checkLater refuses an absolute time too far ahead, once the clock is
// known.
func checkLater(name string, l later, now time.Time) error {
	if l.set && l.in == 0 && l.at.After(now.Add(limits.NotBeforeDays*24*time.Hour)) {
		return obs.Ef(obs.BadRequest, nil, "argument %s must be at most %d days ahead", name, limits.NotBeforeDays)
	}
	return nil
}

// text checks a piece of text against its byte limit; one-line pieces
// may not hold a line break.
func text(name, s string, max int, oneLine bool) (string, error) {
	if len(s) > max {
		return "", obs.Ef(obs.TooLarge, nil, "argument %s is longer than %d bytes", name, max)
	}
	if !utf8.ValidString(s) {
		return "", obs.Ef(obs.BadRequest, nil, "argument %s is not valid UTF-8", name)
	}
	if oneLine && strings.ContainsAny(s, "\r\n") {
		return "", obs.Ef(obs.BadRequest, nil, "argument %s must be one line", name)
	}
	return s, nil
}

// field reads a string field of an object in a list argument.
func field(arg string, k int, m map[string]any, name string) (string, error) {
	return stringish(fmt.Sprintf("%s item %d: %s", arg, k+1, name), m[name])
}

// stringish reads a value bots send as text. A payload sent as a JSON
// object or list is kept as its JSON text, so a bot need not escape it.
func stringish(name string, v any) (string, error) {
	switch x := v.(type) {
	case nil:
		return "", nil
	case string:
		return x, nil
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64), nil
	case bool:
		return strconv.FormatBool(x), nil
	case map[string]any, []any:
		b, err := json.Marshal(x)
		if err != nil {
			return "", obs.Ef(obs.BadRequest, err, "argument %s could not be read as JSON", name)
		}
		return string(b), nil
	}
	return "", obs.Ef(obs.BadRequest, nil, "argument %s must be text", name)
}

// objects reads a list argument of objects.
func objects(args verb.Args, name string) ([]map[string]any, error) {
	list, err := args.List(name)
	if err != nil {
		return nil, err
	}
	out := make([]map[string]any, 0, len(list))
	for k, v := range list {
		m, ok := v.(map[string]any)
		if !ok {
			return nil, obs.Ef(obs.BadRequest, nil, "argument %s item %d must be an object", name, k+1)
		}
		out = append(out, m)
	}
	return out, nil
}
