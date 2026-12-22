package checkout

import (
	"context"
	"fmt"
	"math/rand/v2"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/storage"
	"github.com/rafritts/veratheon-tyrant/internal/storage/memlock"
	"github.com/rafritts/veratheon-tyrant/internal/storage/memstore"
)

// flyCall stands for one request as Fly delivers it: whether it may still
// be replayed, and where the machine asked Fly to send it.
type flyCall struct {
	sendable bool
	mu       sync.Mutex
	to       string
}

type flyCallKey struct{}

func call(sendable bool) (context.Context, *flyCall) {
	c := &flyCall{sendable: sendable}
	return context.WithValue(context.Background(), flyCallKey{}, c), c
}

func (c *flyCall) sentTo() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.to
}

// fakeFly is Elsewhere as on Fly: machines are named "m-…", and only a
// call never replayed is sent.
type fakeFly struct{ self string }

func (f fakeFly) Sendable(ctx context.Context) bool {
	c, _ := ctx.Value(flyCallKey{}).(*flyCall)
	return c != nil && c.sendable
}

func (f fakeFly) Send(ctx context.Context, holder string) bool {
	c, _ := ctx.Value(flyCallKey{}).(*flyCall)
	if c == nil || !c.sendable || holder == f.self || !strings.HasPrefix(holder, "m-") {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.to = holder
	return true
}

func flyMachine(t *testing.T, store storage.ObjectStore, lock storage.Lock, name string, cfg Config) *Manager {
	t.Helper()
	cfg.Holder, cfg.Elsewhere = name, fakeFly{self: name}
	if cfg.KeepEvery == 0 {
		cfg.KeepEvery = 10 * time.Millisecond
	}
	return machine(t, store, lock, cfg)
}

// holdFor has m write once and keep the lock through a long idle hold.
func holdFor(t *testing.T, m *Manager, lock *memlock.Lock, name string) {
	t.Helper()
	if err := m.Write(context.Background(), ws, add("held-by-"+name)); err != nil {
		t.Fatal(err)
	}
	if lock.Holder(ws) != name {
		t.Fatalf("holder %q, want %s", lock.Holder(ws), name)
	}
}

// A write on a machine that does not hold the workspace is not applied
// there and does not wait: it is sent to the holder at once.
func TestAWriteIsSentToTheHolder(t *testing.T) {
	store, lock := memstore.New(), memlock.New(nil)
	a := flyMachine(t, store, lock, "m-a", Config{IdleHold: time.Hour})
	b := flyMachine(t, store, lock, "m-b", Config{IdleHold: time.Hour})
	holdFor(t, a, lock, "m-a")
	puts := store.Count(memstore.OpPut)

	ctx, c := call(true)
	start := time.Now()
	err := b.Write(ctx, ws, add("x"))
	if obs.CodeOf(err) != obs.WorkspaceElsewhere || c.sentTo() != "m-a" {
		t.Fatalf("err %v, sent to %q", err, c.sentTo())
	}
	if took := time.Since(start); took > time.Second {
		t.Fatalf("took %v: a write to be sent on must not wait for the lock", took)
	}
	if store.Count(memstore.OpPut) != puts || lock.Holder(ws) != "m-a" || lock.Wanted(ws) != "" {
		t.Fatal("the machine that sent the write on uploaded, took or reserved something")
	}
	if len(b.Active()) != 0 {
		t.Fatal("no runner may be left on the machine that sent the write on")
	}

	// Fly replays it to the holder, where it is not sendable again.
	replay, _ := call(false)
	if err := a.Write(replay, ws, add("x")); err != nil {
		t.Fatal(err)
	}
	if got := entries(t, a); !got["x"] || len(got) != 2 {
		t.Fatalf("entries %v", got)
	}
}

// A write that cannot be sent on (too large for Fly to replay, or already
// replayed once) reserves the lock: the holder lets go after its current
// group, instead of after its idle hold, and the waiter is next.
func TestAWriteThatCannotBeSentIsServedNext(t *testing.T) {
	for _, tc := range []struct {
		name string
		ctx  func() context.Context
	}{
		{"too large or replayed", func() context.Context { c, _ := call(false); return c }},
		{"not from a door", context.Background},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store, lock := memstore.New(), memlock.New(nil)
			a := flyMachine(t, store, lock, "m-a", Config{IdleHold: time.Hour})
			b := flyMachine(t, store, lock, "m-b", Config{IdleHold: time.Hour, LockWait: time.Hour})
			holdFor(t, a, lock, "m-a")

			start := time.Now()
			if err := b.Write(tc.ctx(), ws, add("big")); err != nil {
				t.Fatal(err)
			}
			if took := time.Since(start); took > 2*time.Second {
				t.Fatalf("took %v against the holder's hour of idle hold", took)
			}
			if lock.Holder(ws) != "m-b" {
				t.Fatalf("holder %q: the lock moved to the waiter", lock.Holder(ws))
			}
			// Now the old holder's own new writes are sent to the new one.
			ctx, c := call(true)
			if err := a.Write(ctx, ws, add("later")); obs.CodeOf(err) != obs.WorkspaceElsewhere || c.sentTo() != "m-b" {
				t.Fatalf("err %v, sent to %q", err, c.sentTo())
			}
		})
	}
}

// A holder with a steady stream of its own writes still lets a waiter in:
// the stream does not starve it, as the idle hold alone did.
func TestASteadyStreamDoesNotStarveAWaiter(t *testing.T) {
	store, lock := memstore.New(), memlock.New(nil)
	a := flyMachine(t, store, lock, "m-a", Config{IdleHold: time.Hour})
	b := flyMachine(t, store, lock, "m-b", Config{IdleHold: time.Hour, LockWait: time.Hour})
	holdFor(t, a, lock, "m-a")

	stop := make(chan struct{})
	var wg sync.WaitGroup
	var streamed atomic.Int32
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; ; i++ {
			select {
			case <-stop:
				return
			default:
			}
			// Replayed calls: they stay on a, whoever holds the lock.
			ctx, _ := call(false)
			if err := a.Write(ctx, ws, add(fmt.Sprintf("stream-%d", i))); err == nil {
				streamed.Add(1)
			}
		}
	}()
	time.Sleep(50 * time.Millisecond)
	ctx, _ := call(false)
	start := time.Now()
	err := b.Write(ctx, ws, add("waiter"))
	took := time.Since(start)
	close(stop)
	wg.Wait()
	if err != nil {
		t.Fatal(err)
	}
	if took > 2*time.Second {
		t.Fatalf("the waiter took %v", took)
	}
	if streamed.Load() == 0 {
		t.Fatal("the stream wrote nothing; the test proved nothing")
	}
}

// A draining machine lets go of the lock as soon as its writes are in,
// even inside its idle hold.
func TestDrainLetsTheLockGo(t *testing.T) {
	store, lock := memstore.New(), memlock.New(nil)
	a := flyMachine(t, store, lock, "m-a", Config{IdleHold: time.Hour})
	holdFor(t, a, lock, "m-a")
	a.Drain()
	deadline := time.Now().Add(2 * time.Second)
	for lock.Holder(ws) != "" {
		if time.Now().After(deadline) {
			t.Fatal("a draining machine kept the lock")
		}
		time.Sleep(5 * time.Millisecond)
	}
	// Writes that reach it while it drains are still served.
	ctx, _ := call(false)
	if err := a.Write(ctx, ws, add("late")); err != nil {
		t.Fatal(err)
	}
	for lock.Holder(ws) != "" {
		if time.Now().After(deadline) {
			t.Fatal("a draining machine kept the lock after a late write")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// Several machines, writers spread over them as Fly's balancer spreads
// them, and Fly's replay played by the test: a call answered
// workspace_elsewhere is sent once to the machine named, where it cannot
// be sent again. Holders come and go (short idle hold), so calls also land
// on a holder that has just let go, and on a machine that has just become
// one. Every acknowledged write is present exactly once, nothing
// unacknowledged is, and no write is refused.
func TestSpreadWritesWithReplay(t *testing.T) {
	store, lock := memstore.New(), memlock.New(nil)
	names := []string{"m-a", "m-b", "m-c"}
	ms := map[string]*Manager{}
	for _, n := range names {
		ms[n] = flyMachine(t, store, lock, n, Config{IdleHold: 3 * time.Millisecond, MaxAttempts: 50})
	}
	const writers, each = 9, 12
	var acked sync.Map
	var ackCount, replays atomic.Int32
	var refused sync.Map
	var wg sync.WaitGroup
	for w := range writers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range each {
				name := fmt.Sprintf("w%d-%d", w, i)
				first := names[rand.IntN(len(names))]
				ctx, c := call(true)
				err := ms[first].Write(ctx, ws, add(name))
				if obs.CodeOf(err) == obs.WorkspaceElsewhere {
					replays.Add(1)
					again, _ := call(false)
					err = ms[c.sentTo()].Write(again, ws, add(name))
				}
				if err != nil {
					refused.Store(name, err)
					continue
				}
				acked.Store(name, true)
				ackCount.Add(1)
				if i%4 == 0 {
					time.Sleep(time.Duration(rand.IntN(8)) * time.Millisecond)
				}
			}
		}()
	}
	wg.Wait()
	refused.Range(func(k, v any) bool {
		t.Errorf("%s refused: %v", k, v)
		return true
	})
	got := entries(t, ms["m-a"])
	acked.Range(func(k, _ any) bool {
		if !got[k.(string)] {
			t.Errorf("acknowledged write %s is missing", k)
		}
		return true
	})
	if len(got) != int(ackCount.Load()) {
		t.Errorf("%d entries but %d acknowledged", len(got), ackCount.Load())
	}
	if replays.Load() == 0 {
		t.Fatal("no call was sent on; the test proved nothing")
	}
	t.Logf("%d acknowledged, %d sent on, %d uploads", ackCount.Load(), replays.Load(), store.Count(memstore.OpPut))
}
