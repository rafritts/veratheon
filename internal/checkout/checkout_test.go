package checkout

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/host"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/sqlite"
	"github.com/rafritts/veratheon-tyrant/internal/storage"
	"github.com/rafritts/veratheon-tyrant/internal/storage/memlock"
	"github.com/rafritts/veratheon-tyrant/internal/storage/memstore"
)

const ws = "ws-one"

// machine is one Manager with its own cache directory, as one Fly machine
// would be. Several can share a store and a lock.
func machine(t *testing.T, store storage.ObjectStore, lock storage.Lock, cfg Config) *Manager {
	t.Helper()
	cache, err := host.New(host.Config{Dir: t.TempDir(), Verify: sqlite.Verify}, store)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.IdleHold == 0 {
		cfg.IdleHold = 5 * time.Millisecond
	}
	m := New(cfg, store, lock, cache, Hooks{})
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		m.Close(ctx)
		cache.Close()
	})
	return m
}

// add is a write that records one named entry. Entries are unique, so an
// entry applied twice fails loudly instead of being counted twice.
func add(name string) WriteFunc {
	return func(ctx context.Context, conn *sql.Conn) error {
		if _, err := conn.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS entries (name TEXT PRIMARY KEY)`); err != nil {
			return err
		}
		_, err := conn.ExecContext(ctx, `INSERT INTO entries (name) VALUES (?)`, name)
		return err
	}
}

func entries(t *testing.T, m *Manager) map[string]bool {
	t.Helper()
	got := map[string]bool{}
	_, err := m.Read(context.Background(), ws, func(ctx context.Context, conn *sql.Conn) error {
		rows, err := conn.QueryContext(ctx, `SELECT name FROM entries`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var n string
			if err := rows.Scan(&n); err != nil {
				return err
			}
			got[n] = true
		}
		return rows.Err()
	})
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	return got
}

func TestWriteThenReadFromAnotherMachine(t *testing.T) {
	store := memstore.New()
	a := machine(t, store, memlock.New(nil), Config{})
	b := machine(t, store, memlock.New(nil), Config{})

	if _, err := a.Read(context.Background(), ws, func(context.Context, *sql.Conn) error { return nil }); obs.CodeOf(err) != obs.WorkspaceNotFound {
		t.Fatalf("a workspace with no file: want workspace_not_found, got %v", err)
	}
	if err := a.Write(context.Background(), ws, add("first")); err != nil {
		t.Fatal(err)
	}
	if err := b.Write(context.Background(), ws, add("second")); err != nil {
		t.Fatal(err)
	}
	for _, m := range []*Manager{a, b} {
		got := entries(t, m)
		if !got["first"] || !got["second"] || len(got) != 2 {
			t.Fatalf("every machine sees every acknowledged write, got %v", got)
		}
	}
}

func TestTheStoredFileIsPlainAndSelfContained(t *testing.T) {
	store := memstore.New()
	m := machine(t, store, nil, Config{})
	if err := m.Write(context.Background(), ws, add("x")); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if _, _, err := store.Get(context.Background(), storage.CurrentKey(ws), "", &buf); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "downloaded.sqlite")
	if err := os.WriteFile(path, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := sqlite.Verify(path); err != nil {
		t.Fatalf("what is in the store must open on its own: %v", err)
	}
	// Bytes 18 and 19 of the header are 1 for a rollback-journal file and 2
	// for a write-ahead-log file, which would need side files to be read.
	if h := buf.Bytes(); h[18] != 1 || h[19] != 1 {
		t.Fatalf("stored file is not in rollback journal mode: %d %d", h[18], h[19])
	}
}

func TestABurstIsGroupedIntoFewUploads(t *testing.T) {
	store := memstore.New()
	m := machine(t, store, memlock.New(nil), Config{})
	store.Delay(memstore.OpPut, 20*time.Millisecond)

	const n = 40
	var wg sync.WaitGroup
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := m.Write(context.Background(), ws, add(fmt.Sprint("e", i))); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if got := len(entries(t, m)); got != n {
		t.Fatalf("want %d entries, got %d", n, got)
	}
	if puts := store.Count(memstore.OpPut); puts > n/4 {
		t.Fatalf("%d writes took %d uploads; they should be grouped", n, puts)
	}
}

// A runner waiting out IdleHold for a burst holds the lock, not the cached
// file: once a write is answered the cache keeps to its budget, even while
// the runners of earlier workspaces still hold their locks.
func TestAnAnsweredWriteLeavesTheCacheWithinBudget(t *testing.T) {
	store := memstore.New()
	const budget = 40 << 10 // one padded file fits, two do not
	cache, err := host.New(host.Config{Dir: t.TempDir(), Verify: sqlite.Verify, Budget: budget}, store)
	if err != nil {
		t.Fatal(err)
	}
	m := New(Config{IdleHold: time.Minute}, store, memlock.New(nil), cache, Hooks{})
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		m.Close(ctx)
		cache.Close()
	})
	pad := func(ctx context.Context, conn *sql.Conn) error {
		if err := add("x")(ctx, conn); err != nil {
			return err
		}
		_, err := conn.ExecContext(ctx, `CREATE TABLE pad (b BLOB); INSERT INTO pad VALUES (randomblob(20000))`)
		return err
	}
	for _, id := range []string{"ws-a", "ws-b", "ws-c"} {
		if err := m.Write(context.Background(), id, pad); err != nil {
			t.Fatal(err)
		}
		s := cache.Snapshot()
		if s.Bytes > budget || len(s.Workspaces) != 1 || s.Workspaces[0].ID != id || s.Workspaces[0].Pins != 0 {
			t.Fatalf("after writing %s, with every earlier runner still holding its lock: %+v", id, s)
		}
		if len(m.Active()) == 0 {
			t.Fatal("the runner should still be holding the lock for a burst")
		}
	}
}

func TestOneFailingWriteDoesNotTouchTheOthers(t *testing.T) {
	store := memstore.New()
	m := machine(t, store, nil, Config{})
	store.Delay(memstore.OpPut, 20*time.Millisecond)
	if err := m.Write(context.Background(), ws, add("seed")); err != nil {
		t.Fatal(err)
	}

	boom := obs.E(obs.RuleBroken, "refused by a Rule", nil)
	half := func(ctx context.Context, conn *sql.Conn) error {
		if _, err := conn.ExecContext(ctx, `INSERT INTO entries (name) VALUES ('half-done')`); err != nil {
			return err
		}
		return boom
	}
	panics := func(context.Context, *sql.Conn) error { panic("bug in a verb") }

	results := make([]error, 4)
	var wg sync.WaitGroup
	for i, fn := range []WriteFunc{add("ok-1"), half, panics, add("ok-2")} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			results[i] = m.Write(context.Background(), ws, fn)
		}()
	}
	wg.Wait()

	if results[0] != nil || results[3] != nil {
		t.Fatalf("good writes must succeed: %v, %v", results[0], results[3])
	}
	if !errors.Is(results[1], boom) {
		t.Fatalf("the failing write gets its own error back, got %v", results[1])
	}
	if obs.CodeOf(results[2]) != obs.Internal {
		t.Fatalf("a panic is an internal error for that write only, got %v", results[2])
	}
	got := entries(t, m)
	if got["half-done"] || !got["ok-1"] || !got["ok-2"] {
		t.Fatalf("a failed write must leave nothing behind: %v", got)
	}
}

func TestAWriteThatChangesNothingUploadsNothing(t *testing.T) {
	store := memstore.New()
	m := machine(t, store, nil, Config{})
	err := m.Write(context.Background(), ws, func(context.Context, *sql.Conn) error {
		return obs.E(obs.NoWriteGrant, "refused", nil)
	})
	if obs.CodeOf(err) != obs.NoWriteGrant {
		t.Fatal(err)
	}
	if store.Count(memstore.OpPut) != 0 {
		t.Fatal("nothing changed, so nothing should have been uploaded")
	}
}

// slipIn makes another machine's write land between this machine's refresh
// and its upload, the given number of times.
func slipIn(t *testing.T, store *memstore.Store, other *Manager, times int) *atomic.Int32 {
	t.Helper()
	var done atomic.Int32
	var busy atomic.Bool
	store.OnCall(func(c memstore.Call) {
		if c.Op != memstore.OpPut || c.After || c.Key != storage.CurrentKey(ws) {
			return
		}
		if !busy.CompareAndSwap(false, true) {
			return // the other machine's own upload
		}
		defer busy.Store(false)
		if int(done.Load()) >= times {
			return
		}
		n := done.Add(1)
		if err := other.Write(context.Background(), ws, add(fmt.Sprint("other-", n))); err != nil {
			t.Errorf("other machine: %v", err)
		}
	})
	return &done
}

func TestARefusedUploadIsRedoneOnTheNewerFile(t *testing.T) {
	store := memstore.New()
	// No lock at all: the conditional upload alone must keep this correct.
	a := machine(t, store, nil, Config{})
	b := machine(t, store, nil, Config{})
	if err := a.Write(context.Background(), ws, add("seed")); err != nil {
		t.Fatal(err)
	}
	slipped := slipIn(t, store, b, 2)

	runs := 0
	ctx, call := obs.Begin(context.Background(), "test", "")
	err := a.Write(ctx, ws, func(ctx context.Context, conn *sql.Conn) error {
		runs++
		return add("mine")(ctx, conn)
	})
	store.OnCall(nil)
	if err != nil {
		t.Fatal(err)
	}
	if slipped.Load() != 2 || runs != 3 {
		t.Fatalf("want 2 refusals and 3 runs, got %d and %d", slipped.Load(), runs)
	}
	st, _, _ := call.Snapshot()
	if st.PushRefusals != 2 {
		t.Fatalf("refusals must be reported on the call, got %d", st.PushRefusals)
	}
	got := entries(t, a)
	for _, want := range []string{"seed", "mine", "other-1", "other-2"} {
		if !got[want] {
			t.Fatalf("missing %q: nothing acknowledged may be lost: %v", want, got)
		}
	}
}

func TestGivingUpAfterTooManyRefusals(t *testing.T) {
	store := memstore.New()
	a := machine(t, store, nil, Config{MaxAttempts: 3})
	b := machine(t, store, nil, Config{})
	if err := a.Write(context.Background(), ws, add("seed")); err != nil {
		t.Fatal(err)
	}
	slipIn(t, store, b, 100)
	err := a.Write(context.Background(), ws, add("mine"))
	store.OnCall(nil)
	if obs.CodeOf(err) != obs.PushRefused {
		t.Fatalf("want push_refused, got %v", err)
	}
	if entries(t, a)["mine"] {
		t.Fatal("a write that was not acknowledged must not be in the store")
	}
}

func TestALostReplyIsNotAcknowledged(t *testing.T) {
	store := memstore.New()
	m := machine(t, store, nil, Config{})
	if err := m.Write(context.Background(), ws, add("seed")); err != nil {
		t.Fatal(err)
	}
	store.LoseReply(memstore.OpPut, 1)
	err := m.Write(context.Background(), ws, add("maybe"))
	if obs.CodeOf(err) != obs.StoreUnreachable {
		t.Fatalf("an unknown outcome must be reported as such, got %v", err)
	}
	// The upload did land. The machine must notice on its next call rather
	// than serve or build on its older copy.
	if !entries(t, m)["maybe"] {
		t.Fatal("the next read must see what the store has")
	}
	if err := m.Write(context.Background(), ws, add("after")); err != nil {
		t.Fatal(err)
	}
	if got := entries(t, m); !got["maybe"] || !got["after"] {
		t.Fatalf("got %v", got)
	}
}

func TestStoreDownRefusesWritesAndMarksReads(t *testing.T) {
	store := memstore.New()
	m := machine(t, store, nil, Config{})
	if err := m.Write(context.Background(), ws, add("seed")); err != nil {
		t.Fatal(err)
	}
	store.Fail(memstore.OpGet, 2, obs.StoreUnreachable)

	if err := m.Write(context.Background(), ws, add("x")); obs.CodeOf(err) != obs.StoreUnreachable {
		t.Fatalf("want store_unreachable, got %v", err)
	}
	stale, err := m.Read(context.Background(), ws, func(context.Context, *sql.Conn) error { return nil })
	if err != nil || !stale {
		t.Fatalf("a read from the cache must work and say it may be out of date: stale=%v err=%v", stale, err)
	}
	// And it recovers by itself.
	if err := m.Write(context.Background(), ws, add("x")); err != nil {
		t.Fatal(err)
	}
}

func TestReadersNeverSeeAnUnacknowledgedWrite(t *testing.T) {
	store := memstore.New()
	m := machine(t, store, nil, Config{})
	if err := m.Write(context.Background(), ws, add("seed")); err != nil {
		t.Fatal(err)
	}
	uploading := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	store.OnCall(func(c memstore.Call) {
		if c.Op == memstore.OpPut && !c.After {
			once.Do(func() { close(uploading); <-release })
		}
	})
	done := make(chan error, 1)
	go func() { done <- m.Write(context.Background(), ws, add("pending")) }()

	<-uploading
	if entries(t, m)["pending"] {
		t.Fatal("a reader saw a write that the store has not accepted")
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	store.OnCall(nil)
	if !entries(t, m)["pending"] {
		t.Fatal("once acknowledged, the write is visible")
	}
}
