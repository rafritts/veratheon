package ratelimit

import (
	"testing"
	"time"
)

func TestLimiter(t *testing.T) {
	now := time.Unix(0, 0)
	l := New(2, time.Minute, func() time.Time { return now })
	if !l.Allow("a") || !l.Allow("a") || l.Allow("a") {
		t.Fatal("third attempt in the window allowed")
	}
	if !l.Allow("b") {
		t.Fatal("addresses are not separate")
	}
	now = now.Add(time.Minute)
	if !l.Allow("a") {
		t.Fatal("a new window did not reset")
	}
}

// A refused attempt is told the time left in its window, which a refused
// attempt does not extend.
func TestTakeReportsTheWait(t *testing.T) {
	start := time.Unix(1000, 0)
	now := start
	l := New(1, time.Minute, func() time.Time { return now })
	if ok, wait := l.Take("a"); !ok || wait != 0 {
		t.Fatalf("first attempt: %v %v", ok, wait)
	}
	now = start.Add(20 * time.Second)
	if ok, wait := l.Take("a"); ok || wait != 40*time.Second {
		t.Fatalf("over the cap 20s in: %v %v, want refused with 40s", ok, wait)
	}
	now = start.Add(59*time.Second + 500*time.Millisecond)
	if ok, wait := l.Take("a"); ok || wait != 500*time.Millisecond {
		t.Fatalf("over the cap at the end: %v %v", ok, wait)
	}
	now = start.Add(time.Minute)
	if ok, _ := l.Take("a"); !ok {
		t.Fatal("the window did not end where the wait said")
	}
}

func TestSeconds(t *testing.T) {
	for _, c := range []struct {
		wait time.Duration
		want int
	}{{0, 1}, {300 * time.Millisecond, 1}, {time.Second, 1}, {1001 * time.Millisecond, 2}, {40 * time.Second, 40}} {
		if got := Seconds(c.wait); got != c.want {
			t.Errorf("Seconds(%v) = %d, want %d", c.wait, got, c.want)
		}
	}
}

// TakeUpTo counts in the same window against the lower cap it is given.
func TestTakeUpToAppliesTheLowerCap(t *testing.T) {
	now := time.Unix(0, 0)
	l := New(4, time.Minute, func() time.Time { return now })
	if ok, _ := l.TakeUpTo("a", 2); !ok {
		t.Fatal("first")
	}
	if ok, _ := l.TakeUpTo("a", 2); !ok {
		t.Fatal("second")
	}
	if ok, wait := l.TakeUpTo("a", 2); ok || wait != time.Minute {
		t.Fatalf("third under a cap of 2: %v %v", ok, wait)
	}
	now = now.Add(time.Minute)
	if ok, _ := l.TakeUpTo("a", 2); !ok {
		t.Fatal("a new window did not reset")
	}
}
