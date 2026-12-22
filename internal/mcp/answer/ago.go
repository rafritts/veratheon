package answer

import (
	"fmt"
	"time"
)

// Ago says how long before now t was, in the words a bot reads quickly:
// "just now" under a minute (and for a t after now), then whole minutes,
// hours and days rounded down, and the date from 30 days on. Every answer
// uses this one, so two verbs never describe one moment differently.
func Ago(now, t time.Time) string {
	d := now.Sub(t)
	plural := func(n int, unit string) string {
		if n == 1 {
			return fmt.Sprintf("1 %s ago", unit)
		}
		return fmt.Sprintf("%d %ss ago", n, unit)
	}
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return plural(int(d/time.Minute), "minute")
	case d < 24*time.Hour:
		return plural(int(d/time.Hour), "hour")
	case d < 30*24*time.Hour:
		return plural(int(d/(24*time.Hour)), "day")
	}
	return "on " + t.UTC().Format("2006-01-02")
}
