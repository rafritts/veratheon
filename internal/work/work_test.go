package work

import (
	"testing"
	"time"
)

func TestEffective(t *testing.T) {
	now := time.Date(2026, 11, 27, 12, 0, 0, 0, time.UTC)
	before, after := now.Add(-time.Minute), now.Add(time.Minute)
	cases := []struct {
		name      string
		it        Item
		threshold int
		want      string
	}{
		{"waiting and ready", Item{State: Waiting, ReadyAt: before}, 3, Waiting},
		{"waiting, ready exactly now", Item{State: Waiting, ReadyAt: now}, 3, Waiting},
		{"waiting, not before later", Item{State: Waiting, ReadyAt: after}, 3, Later},
		{"taken, lease live", Item{State: Taken, Attempts: 1, LeaseUntil: after}, 3, Taken},
		{"taken, lease ends now", Item{State: Taken, Attempts: 1, LeaseUntil: now}, 3, Waiting},
		{"lapsed below threshold", Item{State: Taken, Attempts: 2, LeaseUntil: before}, 3, Waiting},
		{"lapsed at threshold", Item{State: Taken, Attempts: 3, LeaseUntil: before}, 3, Stuck},
		{"lapsed past a lowered threshold", Item{State: Taken, Attempts: 3, LeaseUntil: before}, 1, Stuck},
		{"done stays done", Item{State: Done}, 3, Done},
		{"stuck stays stuck", Item{State: Stuck, Attempts: 1}, 3, Stuck},
		{"dropped stays dropped", Item{State: Dropped}, 3, Dropped},
	}
	for _, c := range cases {
		if got := Effective(c.it, now, c.threshold); got != c.want {
			t.Errorf("%s: got %s, want %s", c.name, got, c.want)
		}
	}
}

func TestAfterFail(t *testing.T) {
	cases := []struct {
		attempts, threshold int
		giveUp              bool
		want                string
	}{
		{1, 3, false, Waiting},
		{2, 3, false, Waiting},
		{3, 3, false, Stuck},
		{1, 3, true, Stuck},
		{1, 1, false, Stuck},
	}
	for _, c := range cases {
		if got := AfterFail(c.attempts, c.threshold, c.giveUp); got != c.want {
			t.Errorf("AfterFail(%d, %d, %v) = %s, want %s", c.attempts, c.threshold, c.giveUp, got, c.want)
		}
	}
}

func TestHolding(t *testing.T) {
	now := time.Date(2026, 11, 27, 12, 0, 0, 0, time.UTC)
	cases := []struct {
		name string
		it   Item
		who  string
		hold bool
		othr bool
	}{
		{"own live lease", Item{State: Taken, TakenBy: "a", LeaseUntil: now.Add(time.Minute)}, "a", true, false},
		{"own lapsed, nobody took it", Item{State: Taken, TakenBy: "a", LeaseUntil: now.Add(-time.Minute)}, "a", true, false},
		{"own lapse recorded, waiting", Item{State: Waiting, TakenBy: "a"}, "a", true, false},
		{"own lapse made it stuck", Item{State: Stuck, TakenBy: "a"}, "a", true, false},
		{"another took it", Item{State: Taken, TakenBy: "b", LeaseUntil: now.Add(time.Minute)}, "a", false, true},
		{"another's lease lapsed", Item{State: Taken, TakenBy: "b", LeaseUntil: now.Add(-time.Minute)}, "a", false, false},
		{"released", Item{State: Waiting}, "a", false, false},
		{"finished", Item{State: Done, TakenBy: "a"}, "a", false, false},
		{"nobody", Item{State: Taken, TakenBy: ""}, "", false, false},
	}
	for _, c := range cases {
		if got := Holding(c.it, c.who); got != c.hold {
			t.Errorf("%s: Holding = %v, want %v", c.name, got, c.hold)
		}
		if got := HeldByOther(c.it, c.who, now); got != c.othr {
			t.Errorf("%s: HeldByOther = %v, want %v", c.name, got, c.othr)
		}
	}
}
