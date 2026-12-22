package checkout

import (
	"bytes"
	"context"
	"database/sql"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/storage"
	"github.com/rafritts/veratheon-tyrant/internal/storage/memlock"
	"github.com/rafritts/veratheon-tyrant/internal/storage/memstore"
)

func TestLockUnreachableIsCarriedOnWithout(t *testing.T) {
	store := memstore.New()
	lock := memlock.New(nil)
	lock.SetUnreachable(true)
	m := machine(t, store, lock, Config{})

	ctx, call := obs.Begin(context.Background(), "test", "")
	if err := m.Write(ctx, ws, add("x")); err != nil {
		t.Fatalf("the lock is a courtesy; a write must not need it: %v", err)
	}
	if st, _, _ := call.Snapshot(); !st.LockSkipped {
		t.Fatal("the call must record that it went on without the lock")
	}
}

func TestBusyWhenAnotherMachineKeepsTheLock(t *testing.T) {
	store := memstore.New()
	lock := memlock.New(nil)
	if ok, err := lock.Take(context.Background(), ws, "someone-else", time.Hour); !ok || err != nil {
		t.Fatal("setup")
	}
	m := machine(t, store, lock, Config{LockWait: 150 * time.Millisecond})
	if err := m.Write(context.Background(), ws, add("x")); obs.CodeOf(err) != obs.WorkspaceBusy {
		t.Fatalf("want workspace_busy, got %v", err)
	}
	if store.Count(memstore.OpPut) != 0 {
		t.Fatal("nothing should have been uploaded")
	}
	// The queue must not be left behind: once the lock frees, writes work.
	if err := lock.Release(context.Background(), ws, "someone-else"); err != nil {
		t.Fatal(err)
	}
	if err := m.Write(context.Background(), ws, add("x")); err != nil {
		t.Fatal(err)
	}
}

func TestTheLockIsReleasedAfterTheBurst(t *testing.T) {
	store := memstore.New()
	lock := memlock.New(nil)
	m := machine(t, store, lock, Config{IdleHold: 10 * time.Millisecond})
	if err := m.Write(context.Background(), ws, add("x")); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for lock.Holder(ws) != "" {
		if time.Now().After(deadline) {
			t.Fatal("the lock was never released")
		}
		time.Sleep(5 * time.Millisecond)
	}
	if len(m.Active()) != 0 {
		t.Fatal("no checkout should remain active")
	}
}

// A write that changes nothing (a take finding nothing, asked again every
// few seconds while it waits) must not keep the lock through the idle
// hold, or another machine's writes would wait on it between the asks.
func TestAWriteThatChangesNothingLetsTheLockGoAtOnce(t *testing.T) {
	store := memstore.New()
	lock := memlock.New(nil)
	m := machine(t, store, lock, Config{IdleHold: time.Hour})
	if err := m.Write(context.Background(), ws, add("seed")); err != nil {
		t.Fatal(err)
	}
	if lock.Holder(ws) == "" {
		t.Fatal("after a write that uploaded, the runner keeps the lock for a burst")
	}
	nothing := obs.E(obs.OK, "nothing to change", nil)
	if err := m.Write(context.Background(), ws, func(context.Context, *sql.Conn) error { return nothing }); err != nothing {
		t.Fatalf("want the write's own error back, got %v", err)
	}
	// Within the hour's idle hold, by far.
	deadline := time.Now().Add(2 * time.Second)
	for lock.Holder(ws) != "" {
		if time.Now().After(deadline) {
			t.Fatal("the lock must be released after a group that uploaded nothing")
		}
		time.Sleep(5 * time.Millisecond)
	}
	if err := m.Write(context.Background(), ws, add("after")); err != nil {
		t.Fatalf("a later write takes the lock again: %v", err)
	}
}

func TestMarkedCopyIsTheFileAsItWasBefore(t *testing.T) {
	store := memstore.New()
	m := machine(t, store, nil, Config{})
	if err := m.Write(context.Background(), ws, add("keep-me")); err != nil {
		t.Fatal(err)
	}
	var before bytes.Buffer
	if _, _, err := store.Get(context.Background(), storage.CurrentKey(ws), "", &before); err != nil {
		t.Fatal(err)
	}

	err := m.Write(context.Background(), ws, func(ctx context.Context, conn *sql.Conn) error {
		KeepMarkedCopy(ctx)
		_, err := conn.ExecContext(ctx, `DROP TABLE entries`)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	copies, err := store.List(context.Background(), storage.HistoryPrefix(storage.Marked, ws))
	if err != nil || len(copies) != 1 {
		t.Fatalf("want one marked copy, got %d (%v)", len(copies), err)
	}
	var kept bytes.Buffer
	if _, _, err := store.Get(context.Background(), copies[0].Key, "", &kept); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(kept.Bytes(), before.Bytes()) {
		t.Fatal("the marked copy must be the file exactly as it was before the write")
	}
}

func TestCloseRefusesNewWritesAndFinishesActiveOnes(t *testing.T) {
	store := memstore.New()
	lock := memlock.New(nil)
	m := machine(t, store, lock, Config{IdleHold: time.Hour})
	store.Delay(memstore.OpPut, 50*time.Millisecond)

	done := make(chan error, 1)
	go func() { done <- m.Write(context.Background(), ws, add("in-flight")) }()
	for store.Count(memstore.OpPut) == 0 {
		time.Sleep(time.Millisecond)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	m.Close(ctx)

	if err := <-done; err != nil {
		t.Fatalf("a checkout that was uploading must finish: %v", err)
	}
	if lock.Holder(ws) != "" {
		t.Fatal("locks are released on shutdown, even inside the idle hold")
	}
	if err := m.Write(context.Background(), ws, add("late")); obs.CodeOf(err) != obs.ShuttingDown {
		t.Fatalf("want shutting_down, got %v", err)
	}
}

// The invariant everything rests on: several machines, no lock, one
// workspace. Every acknowledged write is present exactly once and no
// unacknowledged write is present at all.
func TestManyMachinesNoLockNothingLostNothingTwice(t *testing.T) {
	store := memstore.New()
	const machines, writers, each = 4, 3, 15
	ms := make([]*Manager, machines)
	for i := range ms {
		ms[i] = machine(t, store, nil, Config{MaxAttempts: 50})
	}

	var acked sync.Map
	var ackCount, failCount atomic.Int32
	var wg sync.WaitGroup
	for mi, m := range ms {
		for w := range writers {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for i := range each {
					name := fmt.Sprintf("m%d-w%d-%d", mi, w, i)
					if err := m.Write(context.Background(), ws, add(name)); err != nil {
						failCount.Add(1)
						continue
					}
					acked.Store(name, true)
					ackCount.Add(1)
				}
			}()
		}
	}
	wg.Wait()

	got := entries(t, ms[0])
	acked.Range(func(k, _ any) bool {
		if !got[k.(string)] {
			t.Errorf("acknowledged write %s is missing", k)
		}
		return true
	})
	if len(got) != int(ackCount.Load()) {
		t.Errorf("%d entries in the store but %d acknowledged (%d failed): an unacknowledged write was kept",
			len(got), ackCount.Load(), failCount.Load())
	}
	if ackCount.Load() == 0 {
		t.Fatal("nothing was acknowledged; the test proved nothing")
	}
	t.Logf("%d acknowledged, %d failed, %d uploads", ackCount.Load(), failCount.Load(), store.Count(memstore.OpPut))
}
