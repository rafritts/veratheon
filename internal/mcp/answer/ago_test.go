package answer

import (
	"testing"
	"time"
)

func TestAgo(t *testing.T) {
	now := time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		d    time.Duration
		want string
	}{
		{-time.Hour, "just now"}, // a moment after now
		{0, "just now"},
		{59 * time.Second, "just now"},
		{time.Minute, "1 minute ago"},
		{2 * time.Minute, "2 minutes ago"},
		{time.Hour - time.Second, "59 minutes ago"}, // rounded down
		{time.Hour, "1 hour ago"},
		{3 * time.Hour, "3 hours ago"},
		{24*time.Hour - time.Second, "23 hours ago"},
		{24 * time.Hour, "1 day ago"},
		{47 * time.Hour, "1 day ago"},
		{50 * time.Hour, "2 days ago"},
		{30*24*time.Hour - time.Second, "29 days ago"},
		{30 * 24 * time.Hour, "on 2026-10-27"},
		{40 * 24 * time.Hour, "on 2026-10-17"},
	} {
		if got := Ago(now, now.Add(-c.d)); got != c.want {
			t.Errorf("%v: got %q, want %q", c.d, got, c.want)
		}
	}
}
