package memlock

import (
	"context"
	"testing"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/storage"
)

func TestLock(t *testing.T) {
	ctx := context.Background()
	const ws, hold = "ws1", 60 * time.Second

	type step struct {
		name    string
		do      func(l *Lock, c *Clock) (bool, error)
		want    bool
		wantErr obs.Code
	}
	take := func(who string) func(*Lock, *Clock) (bool, error) {
		return func(l *Lock, _ *Clock) (bool, error) { return l.Take(ctx, ws, who, hold) }
	}
	extend := func(who string) func(*Lock, *Clock) (bool, error) {
		return func(l *Lock, _ *Clock) (bool, error) {
			k, err := l.Keep(ctx, ws, who, hold)
			return k != storage.KeptLost, err
		}
	}
	release := func(who string) func(*Lock, *Clock) (bool, error) {
		return func(l *Lock, _ *Clock) (bool, error) { return true, l.Release(ctx, ws, who) }
	}
	advance := func(d time.Duration) func(*Lock, *Clock) (bool, error) {
		return func(_ *Lock, c *Clock) (bool, error) { c.Advance(d); return true, nil }
	}
	down := func(v bool) func(*Lock, *Clock) (bool, error) {
		return func(l *Lock, _ *Clock) (bool, error) { l.SetUnreachable(v); return true, nil }
	}

	cases := []struct {
		name  string
		steps []step
	}{
		{"second taker waits", []step{
			{"a takes", take("a"), true, ""},
			{"b refused", take("b"), false, ""},
			{"a retakes", take("a"), true, ""},
		}},
		{"hold lapses", []step{
			{"a takes", take("a"), true, ""},
			{"time passes", advance(hold), true, ""},
			{"b takes", take("b"), true, ""},
			{"a cannot extend", extend("a"), false, ""},
			{"b extends", extend("b"), true, ""},
		}},
		{"lapsed holder cannot extend even if untaken", []step{
			{"a takes", take("a"), true, ""},
			{"time passes", advance(hold + time.Second), true, ""},
			{"a cannot extend", extend("a"), false, ""},
		}},
		{"extend keeps the hold", []step{
			{"a takes", take("a"), true, ""},
			{"time passes", advance(hold - time.Second), true, ""},
			{"a extends", extend("a"), true, ""},
			{"time passes", advance(hold - time.Second), true, ""},
			{"b refused", take("b"), false, ""},
		}},
		{"release by non-holder is ignored", []step{
			{"a takes", take("a"), true, ""},
			{"b releases", release("b"), true, ""},
			{"b refused", take("b"), false, ""},
			{"a releases", release("a"), true, ""},
			{"b takes", take("b"), true, ""},
		}},
		{"unreachable", []step{
			{"a takes", take("a"), true, ""},
			{"down", down(true), true, ""},
			{"take fails", take("b"), false, obs.LockUnreachable},
			{"extend fails", extend("a"), false, obs.LockUnreachable},
			{"release fails", release("a"), true, obs.LockUnreachable},
			{"up", down(false), true, ""},
			{"a still holds", extend("a"), true, ""},
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := NewClock(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
			l := New(c.Now)
			for _, s := range tc.steps {
				got, err := s.do(l, c)
				if s.wantErr != "" {
					if obs.CodeOf(err) != s.wantErr {
						t.Fatalf("%s: err = %v, want %s", s.name, err, s.wantErr)
					}
					continue
				}
				if err != nil {
					t.Fatalf("%s: %v", s.name, err)
				}
				if got != s.want {
					t.Fatalf("%s: got %v, want %v", s.name, got, s.want)
				}
			}
		})
	}
}

func TestHolder(t *testing.T) {
	c := NewClock(time.Unix(0, 0))
	l := New(c.Now)
	if _, err := l.Take(context.Background(), "ws", "a", time.Minute); err != nil {
		t.Fatal(err)
	}
	if got := l.Holder("ws"); got != "a" {
		t.Fatalf("holder = %q", got)
	}
	c.Advance(time.Minute)
	if got := l.Holder("ws"); got != "" {
		t.Fatalf("holder after lapse = %q", got)
	}
}

// The reservation mirrors claim_lock in veratheon-supabase
// (supabase/tests/lock_claim.test.sql): a waiter that wants the lock is
// next, the holder is told, and the lock names whom it is kept for.
func TestClaimReserves(t *testing.T) {
	ctx := context.Background()
	c := NewClock(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
	l := New(c.Now)
	claim := func(who string, want bool, expect string) {
		t.Helper()
		got, err := l.Claim(ctx, "ws", who, time.Minute, want)
		if err != nil || got != expect {
			t.Fatalf("claim(%s, want=%v) = %q, %v; want %q", who, want, got, err, expect)
		}
	}
	keep := func(who string, expect storage.Kept) {
		t.Helper()
		if got, err := l.Keep(ctx, "ws", who, time.Minute); err != nil || got != expect {
			t.Fatalf("keep(%s) = %q, %v; want %q", who, got, err, expect)
		}
	}
	claim("a", false, "a")
	claim("b", false, "a")
	keep("a", storage.KeptHeld)
	claim("b", true, "a")
	keep("a", storage.KeptWanted)
	claim("c", true, "a") // reserved for b already: c does not take its place
	if got := l.Wanted("ws"); got != "b" {
		t.Fatalf("wanted by %q", got)
	}
	if err := l.Release(ctx, "ws", "a"); err != nil {
		t.Fatal(err)
	}
	claim("a", false, "b")
	claim("c", true, "b")
	claim("b", true, "b")
	keep("b", storage.KeptHeld)
	if err := l.Release(ctx, "ws", "b"); err != nil {
		t.Fatal(err)
	}
	claim("c", true, "c")

	// A reservation lapses on its own.
	if err := l.Release(ctx, "ws", "c"); err != nil {
		t.Fatal(err)
	}
	claim("a", true, "a")
	claim("b", true, "a")
	if err := l.Release(ctx, "ws", "a"); err != nil {
		t.Fatal(err)
	}
	c.Advance(ReserveFor)
	claim("a", false, "a")
}
