package checkout

import (
	"context"
	"database/sql"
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

// toySchema keeps one number in the file, its version, and brings it to
// target. Raising target is a deploy that adds a migration.
type toySchema struct {
	target   atomic.Int32
	upgrades atomic.Int32 // files Prepare changed
}

func (s *toySchema) version(ctx context.Context, conn *sql.Conn) (int, bool, error) {
	var n int
	if err := conn.QueryRowContext(ctx, `SELECT count(*) FROM sqlite_schema WHERE name = 'schema'`).Scan(&n); err != nil || n == 0 {
		return 0, false, err
	}
	var v int
	err := conn.QueryRowContext(ctx, `SELECT v FROM schema`).Scan(&v)
	return v, true, err
}

func (s *toySchema) Prepare(ctx context.Context, conn *sql.Conn, existed bool) (bool, error) {
	v, ok, err := s.version(ctx, conn)
	target := int(s.target.Load())
	switch {
	case err != nil:
		return false, err
	case !ok:
		_, err := conn.ExecContext(ctx, `CREATE TABLE schema (v INTEGER); INSERT INTO schema VALUES (?)`, target)
		return false, err
	case v > target:
		return false, obs.E(obs.WorkspaceTooNew, "toy file is newer", nil)
	case v == target:
		return false, nil
	}
	if _, err := conn.ExecContext(ctx, `UPDATE schema SET v = ?`, target); err != nil {
		return false, err
	}
	s.upgrades.Add(1)
	return existed, nil
}

func (s *toySchema) Behind(ctx context.Context, conn *sql.Conn) (bool, error) {
	v, _, err := s.version(ctx, conn)
	return v < int(s.target.Load()), err
}

func schemaMachine(t *testing.T, store storage.ObjectStore, lock storage.Lock, s *toySchema) *Manager {
	t.Helper()
	cache, err := host.New(host.Config{Dir: t.TempDir(), Verify: sqlite.Verify}, store)
	if err != nil {
		t.Fatal(err)
	}
	m := New(Config{IdleHold: 5 * time.Millisecond}, store, lock, cache, Hooks{Schema: s})
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		m.Close(ctx)
		cache.Close()
	})
	return m
}

// readVersion reads the file's version through Read, as any reader would.
func readVersion(m *Manager) (int, error) {
	var v int
	_, err := m.Read(context.Background(), ws, func(ctx context.Context, conn *sql.Conn) error {
		return conn.QueryRowContext(ctx, `SELECT v FROM schema`).Scan(&v)
	})
	return v, err
}

func marked(t *testing.T, store *memstore.Store) int {
	t.Helper()
	copies, err := store.List(context.Background(), storage.HistoryPrefix(storage.Marked, ws))
	if err != nil {
		t.Fatal(err)
	}
	return len(copies)
}

// After a deploy, readers on two machines find the file behind: it is
// upgraded once, uploaded with a marked copy of the file as it was, and
// every reader reads the upgraded file.
func TestReadersUpgradeAFileBehindOnce(t *testing.T) {
	store := memstore.New()
	lock := memlock.New(nil)
	s := &toySchema{}
	s.target.Store(1)
	a, b := schemaMachine(t, store, lock, s), schemaMachine(t, store, lock, s)
	if err := a.Write(context.Background(), ws, add("seed")); err != nil {
		t.Fatal(err)
	}
	puts := store.Count(memstore.OpPut)
	s.target.Store(2)
	store.Delay(memstore.OpPut, 20*time.Millisecond)

	const readers = 24
	var wg sync.WaitGroup
	for i := range readers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			m := a
			if i%2 == 1 {
				m = b
			}
			if v, err := readVersion(m); err != nil || v != 2 {
				t.Errorf("reader %d: version %d, err %v", i, v, err)
			}
		}()
	}
	wg.Wait()
	if got := s.upgrades.Load(); got != 1 {
		t.Fatalf("%d upgrades, want 1", got)
	}
	if got := store.Count(memstore.OpPut) - puts; got != 1 {
		t.Fatalf("%d uploads for the upgrade, want 1", got)
	}
	if got := marked(t, store); got != 1 {
		t.Fatalf("%d marked copies, want 1", got)
	}
	// A read of the current file takes no lock and uploads nothing.
	if _, err := readVersion(a); err != nil {
		t.Fatal(err)
	}
	if got := store.Count(memstore.OpPut) - puts; got != 1 {
		t.Fatalf("a read of a current file uploaded: %d", got)
	}
}

// A write group in which no write applies still keeps the upgrade it made.
func TestAnUpgradeIsKeptWhenNoWriteApplies(t *testing.T) {
	store := memstore.New()
	s := &toySchema{}
	s.target.Store(1)
	m := schemaMachine(t, store, nil, s)
	if err := m.Write(context.Background(), ws, add("seed")); err != nil {
		t.Fatal(err)
	}
	s.target.Store(2)
	err := m.Write(context.Background(), ws, func(context.Context, *sql.Conn) error {
		return obs.E(obs.NoWriteGrant, "refused", nil)
	})
	if obs.CodeOf(err) != obs.NoWriteGrant {
		t.Fatal(err)
	}
	upgrades := s.upgrades.Load()
	if v, err := readVersion(m); err != nil || v != 2 {
		t.Fatalf("version %d, err %v", v, err)
	}
	if s.upgrades.Load() != upgrades || marked(t, store) != 1 {
		t.Fatalf("the refused write's group did not keep its upgrade: upgrades %d→%d, marked %d", upgrades, s.upgrades.Load(), marked(t, store))
	}
}

// A file behind cannot be upgraded while the store is down, and is not
// served as it is.
func TestAFileBehindIsNotServedWhileTheStoreIsDown(t *testing.T) {
	store := memstore.New()
	s := &toySchema{}
	s.target.Store(1)
	m := schemaMachine(t, store, nil, s)
	if err := m.Write(context.Background(), ws, add("seed")); err != nil {
		t.Fatal(err)
	}
	s.target.Store(2)
	store.Fail(memstore.OpGet, 1, obs.StoreUnreachable)
	ran := false
	_, err := m.Read(context.Background(), ws, func(context.Context, *sql.Conn) error { ran = true; return nil })
	if obs.CodeOf(err) != obs.StoreUnreachable || ran {
		t.Fatalf("want store_unreachable without reading, got %v (read ran: %v)", err, ran)
	}
	if v, err := readVersion(m); err != nil || v != 2 {
		t.Fatalf("once the store is back: version %d, err %v", v, err)
	}
}

// A file from a newer service is read as it is and never uploaded by a read.
func TestAFileFromANewerServiceIsReadAsItIs(t *testing.T) {
	store := memstore.New()
	s := &toySchema{}
	s.target.Store(3)
	m := schemaMachine(t, store, nil, s)
	if err := m.Write(context.Background(), ws, add("seed")); err != nil {
		t.Fatal(err)
	}
	s.target.Store(2)
	puts := store.Count(memstore.OpPut)
	if v, err := readVersion(m); err != nil || v != 3 {
		t.Fatalf("version %d, err %v", v, err)
	}
	if store.Count(memstore.OpPut) != puts {
		t.Fatal("a read of a newer file uploaded")
	}
	if err := m.Write(context.Background(), ws, add("x")); obs.CodeOf(err) != obs.WorkspaceTooNew {
		t.Fatalf("a write to a newer file: want workspace_too_new, got %v", err)
	}
}
