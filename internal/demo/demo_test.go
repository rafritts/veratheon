package demo

import (
	"strings"
	"testing"
	"time"
)

var made = time.Date(2026, 12, 5, 14, 0, 0, 0, time.UTC)

func at(d time.Duration) *time.Time { t := made.Add(d); return &t }

func TestOverAndDue(t *testing.T) {
	waiting := State{MadeAt: made}
	live := State{MadeAt: made, FirstCallAt: at(time.Minute), EndsAt: at(16 * time.Minute)}
	ended := State{MadeAt: made, FirstCallAt: at(time.Minute), EndsAt: at(16 * time.Minute), EndedAt: at(17 * time.Minute)}
	for _, c := range []struct {
		name      string
		s         State
		now       time.Duration
		over, due bool
	}{
		{"waiting, an hour on", waiting, time.Hour, false, false},
		{"waiting, a day on", waiting, 24 * time.Hour, true, false},
		{"waiting, a day and a minute on", waiting, 24*time.Hour + time.Minute, true, true},
		{"live, before its end", live, 15 * time.Minute, false, false},
		{"live, at its end", live, 16 * time.Minute, true, false},
		{"live, a minute after its end", live, 17 * time.Minute, true, true},
		{"purged", ended, 18 * time.Minute, true, false},
	} {
		now := made.Add(c.now)
		if got := c.s.Over(now); got != c.over {
			t.Errorf("%s: over %v", c.name, got)
		}
		if got := c.s.Due(now); got != c.due {
			t.Errorf("%s: due %v", c.name, got)
		}
	}
}

// The notice stays within the allowance the briefing is given for it, in
// every form, and says each thing the design asks of it.
func TestNoticeSaysItAllWithinItsBudget(t *testing.T) {
	live := State{MadeAt: made, FirstCallAt: at(time.Minute), EndsAt: at(16 * time.Minute)}
	extended := live
	extended.ExtendedAt = at(5 * time.Minute)
	extended.EndsAt = at(31 * time.Minute)
	for _, s := range []State{{MadeAt: made}, live, extended} {
		for _, chief := range []bool{true, false} {
			n := Notice(s, chief, made.Add(2*time.Minute))
			if len(n) > NoticeBudget {
				t.Errorf("notice is %d bytes, over %d:\n%s", len(n), NoticeBudget, n)
			}
			for _, want := range []string{"DEMO WORKSPACE", "deleted at", "Keep nothing real here", "verdict", "Veratheon reads"} {
				if want == "Veratheon reads" && chief {
					want = "so does Veratheon"
				}
				if !strings.Contains(n, want) {
					t.Errorf("notice lacks %q:\n%s", want, n)
				}
			}
			if !s.Extended() && !strings.Contains(n, "library op=workspace extend=true") {
				t.Errorf("notice does not say how to extend:\n%s", n)
			}
		}
	}
	if n := Notice(live, true, made.Add(2*time.Minute)); !strings.Contains(n, "2026-12-05 14:16 UTC (in 14 minutes)") ||
		!strings.Contains(n, "feedback op=verdict") {
		t.Errorf("chief's notice:\n%s", n)
	}
}
