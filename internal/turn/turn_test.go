package turn

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/storage/memlock"
)

const ws = "w_turn"

func TestTake(t *testing.T) {
	cases := []struct {
		name        string
		lock        func() *memlock.Lock // nil: no lock at all
		cancel      bool                 // ctx ends during the wait
		wantCode    obs.Code             // "" for a turn
		wantSkipped bool
	}{
		{name: "no lock: the turn is taken without one", wantSkipped: true},
		{name: "unreachable lock: the turn goes on without it", lock: func() *memlock.Lock {
			l := memlock.New(nil)
			l.SetUnreachable(true)
			return l
		}, wantSkipped: true},
		{name: "free lock: taken", lock: func() *memlock.Lock { return memlock.New(nil) }},
		{name: "held for the whole wait: busy", lock: heldByOther, wantCode: obs.WorkspaceBusy},
		{name: "ctx ends during the wait: the Stopped code", lock: heldByOther, cancel: true, wantCode: obs.ShuttingDown},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			tk := Taker{Holder: "me", Hold: time.Minute, Wait: 150 * time.Millisecond, Stopped: obs.ShuttingDown}
			var l *memlock.Lock
			if c.lock != nil {
				l = c.lock()
				tk.Lock = l
			}
			ctx := context.Background()
			if c.cancel {
				tk.Wait = time.Hour
				var cancel context.CancelFunc
				ctx, cancel = context.WithTimeout(ctx, 50*time.Millisecond)
				defer cancel()
			}
			h, err := tk.Take(ctx, ws, nil)
			if c.wantCode != "" {
				if obs.CodeOf(err) != c.wantCode {
					t.Fatalf("want %s, got %v", c.wantCode, err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if h.Skipped != c.wantSkipped {
				t.Fatalf("Skipped = %v, want %v", h.Skipped, c.wantSkipped)
			}
			if l != nil && !c.wantSkipped && l.Holder(ws) != "me" {
				t.Fatal("a taken turn holds the lock")
			}
			h.Release()
			if l != nil && !c.wantSkipped && l.Holder(ws) != "" {
				t.Fatal("Release lets the lock go")
			}
		})
	}
}

func heldByOther() *memlock.Lock {
	l := memlock.New(nil)
	_, _ = l.Take(context.Background(), ws, "someone-else", time.Hour)
	return l
}

func TestATurnIsKeptPastOneHold(t *testing.T) {
	l := memlock.New(nil)
	h, err := Taker{Lock: l, Holder: "me", Hold: 60 * time.Millisecond, Wait: time.Second}.Take(context.Background(), ws, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Release()
	time.Sleep(200 * time.Millisecond)
	if l.Holder(ws) != "me" {
		t.Fatal("the hold must be extended while the turn lasts")
	}
}

// handOn is a Waiter whose work can all be handed on, or none of it.
type handOn struct {
	mu      sync.Mutex
	canSend bool
	told    []string
}

func (h *handOn) Want() bool { return !h.canSend }
func (h *handOn) Held(holder string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.told = append(h.told, holder)
	return !h.canSend
}

func TestWorkHandedToTheHolder(t *testing.T) {
	l := heldByOther()
	w := &handOn{canSend: true}
	_, err := Taker{Lock: l, Holder: "me", Hold: time.Minute, Wait: time.Hour}.Take(context.Background(), ws, w)
	if obs.CodeOf(err) != obs.WorkspaceElsewhere {
		t.Fatalf("want workspace_elsewhere at once, got %v", err)
	}
	if len(w.told) != 1 || w.told[0] != "someone-else" {
		t.Fatalf("told %v", w.told)
	}
	if l.Wanted(ws) != "" {
		t.Fatal("work handed on reserves nothing")
	}
}

// Work that cannot be handed on reserves the lock: the holder's turn is
// told, lets go, and the waiter gets it before the holder can take it back.
func TestAWaiterIsServedNext(t *testing.T) {
	l := memlock.New(nil)
	holder := Taker{Lock: l, Holder: "holder", Hold: time.Minute, KeepEvery: 10 * time.Millisecond, Wait: time.Second}
	h, err := holder.Take(context.Background(), ws, nil)
	if err != nil {
		t.Fatal(err)
	}
	got := make(chan error, 1)
	go func() {
		w, err := Taker{Lock: l, Holder: "waiter", Hold: time.Minute, Wait: 5 * time.Second}.Take(context.Background(), ws, &handOn{})
		if err == nil {
			defer w.Release()
		}
		got <- err
	}()
	select {
	case <-h.Wanted:
	case <-time.After(3 * time.Second):
		t.Fatal("the holder was never told it is wanted")
	}
	h.Release()
	if got, err := l.Claim(context.Background(), ws, "holder", time.Minute, false); err != nil || got != "waiter" {
		t.Fatalf("the old holder's claim named %q, %v: the lock is kept for the waiter", got, err)
	}
	if err := <-got; err != nil {
		t.Fatalf("the waiter: %v", err)
	}
}
