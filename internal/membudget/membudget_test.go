package membudget

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

func TestTakeAndGiveBack(t *testing.T) {
	ctx := context.Background()
	b := New(100)
	give, err := b.Take(ctx, 60, 0, "a")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.Take(ctx, 50, 0, "b"); obs.CodeOf(err) != obs.RateLimited {
		t.Fatalf("over the budget: %v", err)
	}
	give()
	give() // a second give changes nothing
	if now, peak := b.Used(); now != 0 || peak != 60 {
		t.Fatalf("used %d peak %d", now, peak)
	}
	if _, err := b.Take(ctx, 101, time.Second, "c"); obs.CodeOf(err) != obs.TooLarge {
		t.Fatalf("more than the whole budget: %v", err)
	}
}

// A reservation waits for bytes to come back, up to its wait.
func TestTakeWaitsForBytes(t *testing.T) {
	ctx := context.Background()
	b := New(100)
	give, _ := b.Take(ctx, 80, 0, "a")
	go func() { time.Sleep(20 * time.Millisecond); give() }()
	began := time.Now()
	g2, err := b.Take(ctx, 50, 2*time.Second, "b")
	if err != nil {
		t.Fatal(err)
	}
	g2()
	if d := time.Since(began); d < 15*time.Millisecond || d > time.Second {
		t.Fatalf("waited %s", d)
	}
	hold, _ := b.Take(ctx, 80, 0, "c")
	defer hold()
	began = time.Now()
	if _, err := b.Take(ctx, 50, 30*time.Millisecond, "d"); obs.CodeOf(err) != obs.RateLimited || time.Since(began) < 25*time.Millisecond {
		t.Fatalf("refused after %s: %v", time.Since(began), err)
	}
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := b.Take(cctx, 50, time.Hour, "e"); obs.CodeOf(err) != obs.RateLimited {
		t.Fatalf("a call that ended: %v", err)
	}
}

// The refusal tells the bot what to do, in the service's words.
func TestRefusalSays(t *testing.T) {
	_, err := New(10).Take(context.Background(), 20, 0, "x")
	var s interface{ Say() string }
	if !errors.As(err, &s) || s.Say() == "" {
		t.Fatalf("no sentence: %v", err)
	}
}

func TestHoldGrowsInSteps(t *testing.T) {
	ctx := context.Background()
	b := New(3 * holdStep)
	h := b.Hold(ctx, 0, "rows")
	if err := h.Grow(holdStep + 1); err != nil {
		t.Fatal(err)
	}
	if now, _ := b.Used(); now != 2*holdStep {
		t.Fatalf("held %d", now)
	}
	if err := h.Grow(2 * holdStep); obs.CodeOf(err) != obs.RateLimited {
		t.Fatalf("past the budget: %v", err)
	}
	h.Release()
	if now, _ := b.Used(); now != 0 {
		t.Fatalf("after release %d", now)
	}
}
