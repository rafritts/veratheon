package host

import (
	"bytes"
	"context"
	"errors"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/storage"
	"github.com/rafritts/veratheon-tyrant/internal/storage/memstore"
)

// Good files start with "OK"; Verify refuses anything else.
func verify(path string) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if !bytes.HasPrefix(b, []byte("OK")) {
		return errors.New("bad header")
	}
	return nil
}

type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (k *clock) Now() time.Time {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.t
}

func (k *clock) Add(d time.Duration) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.t = k.t.Add(d)
}

type rig struct {
	t     *testing.T
	store *memstore.Store
	clock *clock
	dir   string
	c     *Cache
}

func newRig(t *testing.T, mut func(*Config)) *rig {
	t.Helper()
	r := &rig{t: t, store: memstore.New(), clock: &clock{t: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}, dir: t.TempDir()}
	r.c = r.open(mut)
	return r
}

func (r *rig) open(mut func(*Config)) *Cache {
	r.t.Helper()
	cfg := Config{Dir: r.dir, Verify: verify, Now: r.clock.Now}
	if mut != nil {
		mut(&cfg)
	}
	c, err := New(cfg, r.store)
	if err != nil {
		r.t.Fatal(err)
	}
	r.t.Cleanup(c.Close)
	return c
}

func (r *rig) put(id, content string) string {
	r.t.Helper()
	etag, err := r.store.Put(context.Background(), storage.CurrentKey(id), strings.NewReader(content), int64(len(content)), storage.PutCondition{})
	if err != nil {
		r.t.Fatal(err)
	}
	return etag
}

func (r *rig) pin(id string) *Entry {
	r.t.Helper()
	e, err := r.c.Pin(id)
	if err != nil {
		r.t.Fatal(err)
	}
	return e
}

func (r *rig) refresh(e *Entry) State {
	r.t.Helper()
	st, err := e.Refresh(context.Background())
	if err != nil {
		r.t.Fatal(err)
	}
	return st
}

// pulled pins, refreshes and unpins, leaving the workspace cached.
func (r *rig) pulled(id string) State {
	r.t.Helper()
	e := r.pin(id)
	defer e.Unpin()
	return r.refresh(e)
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// gate holds every Get before it runs until opened, and tracks how many are
// held or running at once.
type gate struct {
	open              chan struct{}
	mu                sync.Mutex
	active, maxActive int
}

func newGate(s *memstore.Store) *gate {
	g := &gate{open: make(chan struct{})}
	s.OnCall(func(c memstore.Call) {
		if c.Op != memstore.OpGet {
			return
		}
		g.mu.Lock()
		if c.After {
			g.active--
			g.mu.Unlock()
			return
		}
		g.active++
		g.maxActive = max(g.maxActive, g.active)
		g.mu.Unlock()
		<-g.open
	})
	return g
}

func (g *gate) counts() (active, maxActive int) {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.active, g.maxActive
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(time.Millisecond)
	}
}

func waiters(c *Cache, e *Entry) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	if e.flight == nil {
		return 0
	}
	return e.flight.waiters
}

func wantCode(t *testing.T, err error, code obs.Code) {
	t.Helper()
	if obs.CodeOf(err) != code {
		t.Fatalf("want %s, got %v", code, err)
	}
}
