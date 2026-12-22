package watch

import (
	"strconv"
	"strings"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

// sinceLast is the since= value meaning "since your last digest".
const sinceLast = "last"

// parseWhen reads a time the forgiving ways a bot writes one: an age
// ("90m", "24h", "7d", "2w"), "now", "today", "yesterday", a UTC day
// ("2026-11-20"), or a UTC time ("2026-11-20T10:00", "2026-11-20 10:00",
// RFC 3339). Every form is UTC unless it carries its own offset.
func parseWhen(arg, s string, now time.Time) (time.Time, error) {
	s = strings.ToLower(strings.TrimSpace(s))
	now = now.UTC()
	midnight := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	switch s {
	case "now":
		return now, nil
	case "today":
		return midnight, nil
	case "yesterday":
		return midnight.AddDate(0, 0, -1), nil
	}
	if d, ok := age(s); ok {
		return now.Add(-d), nil
	}
	for _, layout := range []string{"2006-01-02", "2006-01-02t15:04", "2006-01-02 15:04", "2006-01-02t15:04:05", "2006-01-02 15:04:05"} {
		if t, err := time.ParseInLocation(layout, s, time.UTC); err == nil {
			return t, nil
		}
	}
	if t, err := time.Parse(time.RFC3339, strings.ToUpper(s)); err == nil {
		return t.UTC(), nil
	}
	return time.Time{}, obs.Ef(obs.BadRequest, nil, "argument %s must be an age such as 24h or 7d, today, a day such as 2026-11-20, or a time such as 2026-11-20T10:00", arg)
}

// age reads "<n><unit>" with unit m, h, d or w.
func age(s string) (time.Duration, bool) {
	if len(s) < 2 {
		return 0, false
	}
	n, err := strconv.Atoi(s[:len(s)-1])
	if err != nil || n < 0 || n > 100000 {
		return 0, false
	}
	unit := map[byte]time.Duration{'m': time.Minute, 'h': time.Hour, 'd': 24 * time.Hour, 'w': 7 * 24 * time.Hour}[s[len(s)-1]]
	if unit == 0 {
		return 0, false
	}
	return time.Duration(n) * unit, true
}

// stamp is a time as every answer shows it: "2026-11-25 09:00 UTC (1 day
// ago)".
func stamp(t, now time.Time) string {
	s := t.UTC().Format("2006-01-02 15:04 UTC")
	if t.After(now.Add(time.Minute)) {
		return s + " (in " + strings.TrimSuffix(answer.Ago(t, now), " ago") + ")"
	}
	ago := answer.Ago(now, t)
	if strings.HasPrefix(ago, "on ") {
		return s
	}
	return s + " (" + ago + ")"
}

// ago is answer.Ago, kept short in lists: "3 hours ago", "on 2026-08-01".
func ago(now, t time.Time) string {
	if t.IsZero() {
		return "never"
	}
	return answer.Ago(now, t)
}
