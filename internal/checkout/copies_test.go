package checkout

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/host"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/sqlite"
	"github.com/rafritts/veratheon-tyrant/internal/storage"
	"github.com/rafritts/veratheon-tyrant/internal/storage/memstore"
)

// The hourly copy is of the file just accepted, made after the write is
// answered; Idle is how a caller waits for it.
func TestRoutineCopyFollowsTheAnswerAndIdleWaitsForIt(t *testing.T) {
	store := memstore.New()
	cache, err := host.New(host.Config{Dir: t.TempDir(), Verify: sqlite.Verify}, store)
	if err != nil {
		t.Fatal(err)
	}
	defer cache.Close()
	at := time.Date(2026, 3, 1, 9, 0, 0, 0, time.UTC)
	m := New(Config{IdleHold: 5 * time.Millisecond, Now: func() time.Time { return at }}, store, nil, cache, Hooks{
		CopiesDue: func(context.Context, *sql.Conn, time.Time) ([]storage.HistoryKind, error) {
			return []storage.HistoryKind{storage.Hourly}, nil
		},
	})
	defer m.Close(context.Background())

	release := make(chan struct{})
	store.OnCall(func(c memstore.Call) {
		if c.Op == memstore.OpCopy && !c.After {
			<-release
		}
	})
	if err := m.Write(context.Background(), ws, add("a")); err != nil {
		t.Fatalf("the write is answered while its copy waits: %v", err)
	}
	short, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if err := m.Idle(short, ws); obs.CodeOf(err) != obs.Timeout {
		t.Fatalf("Idle must wait for the copy: %v", err)
	}
	close(release)
	if err := m.Idle(context.Background(), ws); err != nil {
		t.Fatal(err)
	}
	store.OnCall(nil)

	key := storage.HistoryKey(storage.Hourly, ws, at)
	copied, err := store.Head(context.Background(), key)
	if err != nil {
		t.Fatalf("hourly copy: %v", err)
	}
	current, _ := store.Head(context.Background(), storage.CurrentKey(ws))
	if copied.ETag != current.ETag {
		t.Fatal("the hourly copy is the file just accepted")
	}
	if err := m.Idle(context.Background(), "never-written"); err != nil {
		t.Fatalf("a workspace with no checkout is idle: %v", err)
	}
}

// A routine copy that fails costs that copy only: the write it follows was
// already answered and stands.
func TestAFailedRoutineCopyLeavesTheWriteAndIsOwed(t *testing.T) {
	store := memstore.New()
	cache, err := host.New(host.Config{Dir: t.TempDir(), Verify: sqlite.Verify}, store)
	if err != nil {
		t.Fatal(err)
	}
	defer cache.Close()
	asked := 0
	m := New(Config{IdleHold: 5 * time.Millisecond}, store, nil, cache, Hooks{
		// Due once, as the real hook is: it records in the file that it asked.
		CopiesDue: func(context.Context, *sql.Conn, time.Time) ([]storage.HistoryKind, error) {
			asked++
			if asked > 1 {
				return nil, nil
			}
			return []storage.HistoryKind{storage.Hourly}, nil
		},
	})
	defer m.Close(context.Background())
	store.Fail(memstore.OpCopy, 1, obs.StoreUnreachable)
	if err := m.Write(context.Background(), ws, add("a")); err != nil {
		t.Fatal(err)
	}
	if err := m.Idle(context.Background(), ws); err != nil {
		t.Fatal(err)
	}
	if got, _ := store.List(context.Background(), storage.HistoryPrefix(storage.Hourly, ws)); len(got) != 0 {
		t.Fatalf("the failed copy is not retried at once: %v", got)
	}
	if !entries(t, m)["a"] {
		t.Fatal("the write stands")
	}

	// The copy is owed, and the next accepted upload makes it.
	if err := m.Write(context.Background(), ws, add("b")); err != nil {
		t.Fatal(err)
	}
	if err := m.Idle(context.Background(), ws); err != nil {
		t.Fatal(err)
	}
	if got, _ := store.List(context.Background(), storage.HistoryPrefix(storage.Hourly, ws)); len(got) != 1 {
		t.Fatalf("the owed copy must be made with the next upload, got %v", got)
	}
}
