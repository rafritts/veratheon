package fslock

import (
	"context"
	"testing"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/storage"
	"github.com/rafritts/veratheon-tyrant/internal/storage/memlock"
)

func TestLockLifecycle(t *testing.T) {
	clk := memlock.NewClock(time.Date(2026, 12, 22, 0, 0, 0, 0, time.UTC))
	l, err := New(t.TempDir(), clk.Now)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	got, err := l.Claim(ctx, "ws-1", "m1", 10*time.Second, false)
	if err != nil || got != "m1" {
		t.Fatalf("claim m1: got %q, %v", got, err)
	}
	got, err = l.Claim(ctx, "ws-1", "m2", 10*time.Second, true)
	if err != nil || got != "m1" {
		t.Fatalf("claim m2 while held: got %q, %v", got, err)
	}
	kept, err := l.Keep(ctx, "ws-1", "m1", 10*time.Second)
	if err != nil || kept != storage.KeptWanted {
		t.Fatalf("keep m1 when m2 wants: got %q, %v", kept, err)
	}
	if err := l.Release(ctx, "ws-1", "m1"); err != nil {
		t.Fatal(err)
	}
	// Reserved for m2, so m3 cannot steal it.
	got, err = l.Claim(ctx, "ws-1", "m3", 10*time.Second, false)
	if err != nil || got != "m2" {
		t.Fatalf("claim m3 while reserved for m2: got %q, %v", got, err)
	}
	got, err = l.Claim(ctx, "ws-1", "m2", 10*time.Second, false)
	if err != nil || got != "m2" {
		t.Fatalf("claim m2 on reservation: got %q, %v", got, err)
	}
	clk.Advance(11 * time.Second)
	kept, err = l.Keep(ctx, "ws-1", "m2", 10*time.Second)
	if err != nil || kept != storage.KeptLost {
		t.Fatalf("keep after lapse: got %q, %v", kept, err)
	}
}
