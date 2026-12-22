package retention

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"testing"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/checkout"
	"github.com/rafritts/veratheon-tyrant/internal/host"
	"github.com/rafritts/veratheon-tyrant/internal/sqlite"
	"github.com/rafritts/veratheon-tyrant/internal/storage"
)

const ws = "ws-ret"

// testMeta stands in for store.MetaGet / store.MetaSet over the same table.
var testMeta = Meta{
	Get: func(ctx context.Context, conn *sql.Conn, key string) (string, bool, error) {
		if err := ensureMeta(ctx, conn); err != nil {
			return "", false, err
		}
		var v string
		err := conn.QueryRowContext(ctx, `SELECT value FROM v_meta WHERE key = ?`, key).Scan(&v)
		if err == sql.ErrNoRows {
			return "", false, nil
		}
		return v, err == nil, err
	},
	Set: func(ctx context.Context, conn *sql.Conn, key, value string) error {
		if err := ensureMeta(ctx, conn); err != nil {
			return err
		}
		_, err := conn.ExecContext(ctx, `INSERT INTO v_meta (key, value) VALUES (?, ?)
			ON CONFLICT (key) DO UPDATE SET value = excluded.value`, key, value)
		return err
	},
}

func ensureMeta(ctx context.Context, conn *sql.Conn) error {
	_, err := conn.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS v_meta (key TEXT PRIMARY KEY, value TEXT NOT NULL) WITHOUT ROWID`)
	return err
}

// clock is a settable time shared by every machine in a test.
type clock struct {
	mu sync.Mutex
	t  time.Time
}

func newClock() *clock { return &clock{t: time.Date(2026, 3, 1, 9, 0, 0, 0, time.UTC)} }

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *clock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

// machine is one checkout.Manager with its own cache, retaining copies on
// the shared clock.
func machine(t *testing.T, store storage.ObjectStore, lock storage.Lock, clk *clock) *checkout.Manager {
	t.Helper()
	cache, err := host.New(host.Config{Dir: t.TempDir(), Verify: sqlite.Verify}, store)
	if err != nil {
		t.Fatal(err)
	}
	m := checkout.New(checkout.Config{IdleHold: 5 * time.Millisecond, Now: clk.Now}, store, lock, cache,
		checkout.Hooks{CopiesDue: CopiesDue(testMeta)})
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		m.Close(ctx)
		cache.Close()
	})
	return m
}

func restorer(t *testing.T, store storage.ObjectStore, lock storage.Lock, clk *clock, alerts Alerter) *Restorer {
	t.Helper()
	r, err := New(Config{Store: store, Lock: lock, Verify: sqlite.Verify, Scratch: t.TempDir(), Alerter: alerts, Now: clk.Now})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func add(name string) checkout.WriteFunc {
	return func(ctx context.Context, conn *sql.Conn) error {
		if _, err := conn.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS entries (name TEXT PRIMARY KEY)`); err != nil {
			return err
		}
		_, err := conn.ExecContext(ctx, `INSERT INTO entries (name) VALUES (?)`, name)
		return err
	}
}

// mustWrite writes and then waits for the routine copies, which the
// checkout makes after the write is answered.
func mustWrite(t *testing.T, m *checkout.Manager, fn checkout.WriteFunc) {
	t.Helper()
	if err := m.Write(context.Background(), ws, fn); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := m.Idle(ctx, ws); err != nil {
		t.Fatal(err)
	}
}

// copyNames reads the entries in a retained copy, sorted.
func copyNames(t *testing.T, store storage.ObjectStore, key string) []string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "copy.sqlite")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = store.Get(context.Background(), key, "", f)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		t.Fatalf("get %s: %v", key, err)
	}
	db, err := sqlite.OpenRead(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	rows, err := db.Query(`SELECT name FROM entries ORDER BY name`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var got []string
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			t.Fatal(err)
		}
		got = append(got, n)
	}
	return got
}

// copyAt returns the key of the copy of kind made at at.
func copyAt(t *testing.T, store storage.ObjectStore, kind storage.HistoryKind, at time.Time) string {
	t.Helper()
	key := storage.HistoryKey(kind, ws, at)
	if _, err := store.Head(context.Background(), key); err != nil {
		t.Fatalf("no %s copy at %v: %v", kind, at, err)
	}
	return key
}

// names reads the entries a machine serves, sorted.
func names(t *testing.T, m *checkout.Manager) []string {
	t.Helper()
	got, err := readNames(m)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	return got
}

func readNames(m *checkout.Manager) ([]string, error) {
	var got []string
	_, err := m.Read(context.Background(), ws, func(ctx context.Context, conn *sql.Conn) error {
		got = nil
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
			got = append(got, n)
		}
		return rows.Err()
	})
	sort.Strings(got)
	return got, err
}

// alerts records what was raised.
type alerts struct {
	mu   sync.Mutex
	seen []string
}

func (a *alerts) Raise(_ context.Context, kind, workspaceID string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.seen = append(a.seen, kind+" "+workspaceID)
}

func (a *alerts) list() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]string(nil), a.seen...)
}
