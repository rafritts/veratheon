package find

import (
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

// units are the lengths a relative time may be written in.
var units = map[string]time.Duration{
	"m": time.Minute, "min": time.Minute, "mins": time.Minute, "minute": time.Minute, "minutes": time.Minute,
	"h": time.Hour, "hr": time.Hour, "hrs": time.Hour, "hour": time.Hour, "hours": time.Hour,
	"d": 24 * time.Hour, "day": 24 * time.Hour, "days": 24 * time.Hour,
	"w": 7 * 24 * time.Hour, "week": 7 * 24 * time.Hour, "weeks": 7 * 24 * time.Hour,
	"mo": 30 * 24 * time.Hour, "month": 30 * 24 * time.Hour, "months": 30 * 24 * time.Hour,
	"y": 365 * 24 * time.Hour, "year": 365 * 24 * time.Hour, "years": 365 * 24 * time.Hour,
}

// readWhen reads since= or before=: a date (2026-03-01), a time
// (2026-03-01T09:00:00Z), a length back from now (7d, 3 weeks, "2 days
// ago"), today or yesterday. "" is no bound.
func readWhen(arg, s string, now time.Time) (time.Time, error) {
	s = strings.ToLower(strings.TrimSpace(s))
	if s == "" {
		return time.Time{}, nil
	}
	day := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	switch s {
	case "today":
		return day, nil
	case "yesterday":
		return day.AddDate(0, 0, -1), nil
	case "last week", "this week":
		return now.AddDate(0, 0, -7), nil
	case "last month", "this month":
		return now.AddDate(0, -1, 0), nil
	}
	upper := strings.ToUpper(s)
	for _, layout := range []string{time.RFC3339, "2006-01-02T15:04", "2006-01-02 15:04", "2006-01-02"} {
		if t, err := time.ParseInLocation(layout, upper, time.UTC); err == nil {
			return t, nil
		}
	}
	rest := strings.TrimSpace(strings.TrimSuffix(s, "ago"))
	rest = strings.TrimSpace(strings.TrimPrefix(rest, "last"))
	i := strings.IndexFunc(rest, func(r rune) bool { return !unicode.IsDigit(r) })
	n := 1
	if i != 0 {
		if i < 0 {
			i = len(rest)
		}
		v, err := strconv.Atoi(rest[:i])
		if err != nil || v > 100000 {
			return time.Time{}, bad(arg)
		}
		n = v
	}
	unit, ok := units[strings.TrimSpace(rest[i:])]
	if !ok {
		return time.Time{}, bad(arg)
	}
	return now.Add(-time.Duration(n) * unit), nil
}

func bad(arg string) error {
	return obs.Ef(obs.BadRequest, nil, "argument %s must be a date (2026-03-01), a time (2026-03-01T09:00:00Z), a length back from now (7d, 12h, 3 weeks) or today or yesterday", arg)
}
