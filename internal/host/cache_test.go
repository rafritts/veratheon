package host

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/storage/memstore"
)

func TestIdleEviction(t *testing.T) {
	r := newRig(t, func(c *Config) { c.IdleAfter = 30 * time.Minute })
	r.put("idle", "OK idle")
	r.put("held", "OK held")
	idle := r.pulled("idle")
	held := r.pin("held")
	defer held.Unpin()
	r.refresh(held)

	r.clock.Add(29 * time.Minute)
	r.c.sweep()
	if !exists(idle.Path) {
		t.Fatal("evicted before IdleAfter")
	}
	r.clock.Add(2 * time.Minute)
	r.c.sweep()
	if exists(filepath.Join(r.dir, "idle")) {
		t.Fatal("idle entry not evicted")
	}
	if !exists(filepath.Join(r.dir, "held", "workspace.sqlite")) {
		t.Fatal("pinned entry evicted")
	}
}

func TestBudgetEvictsLeastRecentlyUsedUnpinned(t *testing.T) {
	r := newRig(t, func(c *Config) { c.Budget = 300 })
	body := "OK" + strings.Repeat("x", 98) // 100 bytes
	for _, id := range []string{"a", "b", "c", "d"} {
		r.put(id, body)
	}
	a := r.pin("a") // oldest, but pinned
	defer a.Unpin()
	r.refresh(a)
	for _, id := range []string{"b", "c"} {
		r.clock.Add(time.Second)
		r.pulled(id)
	}
	r.clock.Add(time.Second)
	r.pulled("d") // 400 bytes would not fit: b goes, before d is installed

	for id, want := range map[string]bool{"a": true, "b": false, "c": true, "d": true} {
		if got := exists(filepath.Join(r.dir, id, "workspace.sqlite")); got != want {
			t.Errorf("%s cached = %v, want %v", id, got, want)
		}
	}
	if s := r.c.Snapshot(); s.Bytes != 300 || len(s.Workspaces) != 3 {
		t.Fatalf("snapshot %+v", s)
	}
}

// A cache held over its budget by files in use is back within it the moment
// the last of them is let go, not at the next download or sweep.
func TestUnpinRestoresTheBudget(t *testing.T) {
	r := newRig(t, func(c *Config) { c.Budget = 200 })
	body := "OK" + strings.Repeat("x", 98) // 100 bytes
	var held []*Entry
	for _, id := range []string{"a", "b", "c"} {
		r.put(id, body)
		r.clock.Add(time.Second)
		e := r.pin(id)
		r.refresh(e)
		held = append(held, e)
	}
	if s := r.c.Snapshot(); s.Bytes != 300 {
		t.Fatalf("every file is in use, so none can go: %+v", s)
	}
	held[0].Unpin() // a is the least recently used and now free
	if s := r.c.Snapshot(); s.Bytes != 200 || exists(filepath.Join(r.dir, "a")) {
		t.Fatalf("a is removed as soon as it is let go: %+v", s)
	}
	held[2].Unpin()
	held[1].Unpin()
	if s := r.c.Snapshot(); s.Bytes != 200 || !exists(filepath.Join(r.dir, "b", "workspace.sqlite")) || !exists(filepath.Join(r.dir, "c", "workspace.sqlite")) {
		t.Fatalf("within budget, nothing more goes: %+v", s)
	}
}

func TestRestartReusesCache(t *testing.T) {
	r := newRig(t, nil)
	etag := r.put("ws1", "OK one")
	r.put("ws2", "OK two")
	r.pulled("ws1")
	r.pulled("ws2")
	r.c.Close()
	// Without its etag file a copy is not trusted.
	if err := os.Remove(filepath.Join(r.dir, "ws2", "etag")); err != nil {
		t.Fatal(err)
	}

	r.c = r.open(nil)
	gets := r.store.Count(memstore.OpGet)
	s := r.c.Snapshot()
	if len(s.Workspaces) != 1 || s.Workspaces[0].ID != "ws1" || s.Workspaces[0].ETag != etag {
		t.Fatalf("adopted %+v", s.Workspaces)
	}
	before, _ := os.Stat(filepath.Join(r.dir, "ws1", "workspace.sqlite"))
	st := r.pulled("ws1")
	after, _ := os.Stat(st.Path)
	if st.ETag != etag || !os.SameFile(before, after) {
		t.Fatalf("restarted cache downloaded again: %+v", st)
	}
	if st := r.pulled("ws2"); readFile(t, st.Path) != "OK two" {
		t.Fatal("untrusted copy not pulled again")
	}
	if got := r.store.Count(memstore.OpGet) - gets; got != 2 {
		t.Fatalf("want 2 gets, got %d", got)
	}
}

func TestNewRemovesCrashLeftovers(t *testing.T) {
	r := newRig(t, nil)
	r.put("ws1", "OK one")
	st := r.pulled("ws1")
	r.c.Close()
	ws := filepath.Join(r.dir, "ws1")
	leftovers := []string{
		filepath.Join(ws, ".pull-123"),
		filepath.Join(ws, ".work-abc"),
		filepath.Join(ws, ".etag-def"),
		filepath.Join(r.dir, ".evict-0011", "workspace.sqlite"),
	}
	for _, p := range leftovers {
		_ = os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte("junk"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	unrelated := filepath.Join(r.dir, "notes.txt")
	_ = os.WriteFile(unrelated, []byte("x"), 0o644)

	r.c = r.open(nil)
	for _, p := range leftovers {
		if exists(p) {
			t.Errorf("leftover %s not removed", p)
		}
	}
	if !exists(st.Path) || !exists(unrelated) {
		t.Fatal("New removed more than its own leftovers")
	}
}

func TestHostileWorkspaceIDs(t *testing.T) {
	r := newRig(t, nil)
	bad := []string{"", ".", "..", "../x", "a/b", `a\b`, ".hidden", ".evict-1", "a\x00b", "a b", "ü", "/abs", strings.Repeat("a", 129)}
	for _, id := range bad {
		if _, err := r.c.Pin(id); obs.CodeOf(err) != obs.BadRequest {
			t.Errorf("Pin(%q) = %v, want bad_request", id, err)
		}
	}
	for _, id := range []string{"ws_1", "abc-DEF.2", "a..b", strings.Repeat("a", 128)} {
		e, err := r.c.Pin(id)
		if err != nil {
			t.Errorf("Pin(%q): %v", id, err)
			continue
		}
		e.Unpin()
	}
}

func TestEventsAreLogged(t *testing.T) {
	var buf bytes.Buffer
	var mu sync.Mutex
	if _, err := obs.Init(obs.Config{Service: "test", Out: lockedWriter{&mu, &buf}}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = obs.Init(obs.Config{Service: "test", Out: os.Stdout}) })

	r := newRig(t, func(c *Config) { c.IdleAfter = time.Minute })
	r.put("ws1", "OK one")
	r.pulled("ws1")
	r.put("ws1", "OK two")
	r.pulled("ws1")
	r.clock.Add(2 * time.Minute)
	r.c.sweep()

	mu.Lock()
	defer mu.Unlock()
	var pulls []bool
	evicted := ""
	for _, l := range strings.Split(strings.TrimSpace(buf.String()), "\n") {
		m := map[string]any{}
		if err := json.Unmarshal([]byte(l), &m); err != nil {
			t.Fatalf("not JSON: %q", l)
		}
		switch m["event"] {
		case "cache_pull":
			pulls = append(pulls, m["cold"].(bool))
		case "cache_evict":
			evicted = m["reason"].(string)
		}
	}
	if fmt.Sprint(pulls) != "[true false]" || evicted != "idle" {
		t.Fatalf("pulls %v evicted %q\n%s", pulls, evicted, buf.String())
	}
	if strings.Contains(buf.String(), "OK one") {
		t.Fatal("content in logs")
	}
}

type lockedWriter struct {
	mu *sync.Mutex
	b  *bytes.Buffer
}

func (w lockedWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.b.Write(p)
}

func TestRunAndCloseLeaveNoGoroutines(t *testing.T) {
	base := runtime.NumGoroutine()
	r := newRig(t, func(c *Config) { c.IdleAfter = 40 * time.Millisecond })
	ctx, cancel := context.WithCancel(context.Background())
	ran := make(chan struct{})
	go func() { r.c.Run(ctx); close(ran) }()

	// An abandoned pull, still blocked in the store.
	r.put("ws1", "OK")
	g := newGate(r.store)
	e := r.pin("ws1")
	rctx, rcancel := context.WithCancel(context.Background())
	rcancel()
	_, err := e.Refresh(rctx)
	wantCode(t, err, obs.Timeout)
	e.Unpin()

	cancel()
	<-ran
	close(g.open)
	r.c.Close()
	waitFor(t, "goroutines to end", func() bool { return runtime.NumGoroutine() <= base })
}

// Many callers pin, refresh, install and unpin while eviction runs hard. A
// pinned copy must stay readable and on disk the copy must always match its
// etag file.
func TestStress(t *testing.T) {
	r := newRig(t, func(c *Config) { c.Budget = 400; c.IdleAfter = time.Millisecond; c.MaxPulls = 3 })
	ids := []string{"w0", "w1", "w2", "w3", "w4", "w5", "w6", "w7"}
	for _, id := range ids {
		r.put(id, "OK "+id+strings.Repeat(".", 90))
	}
	stop := make(chan struct{})
	var bg sync.WaitGroup
	bg.Add(1)
	go func() {
		defer bg.Done()
		for {
			select {
			case <-stop:
				return
			default:
				r.clock.Add(time.Millisecond)
				r.c.sweep()
			}
		}
	}()

	var wg sync.WaitGroup
	for w := range 24 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			rng := rand.New(rand.NewPCG(uint64(w), 1))
			for i := range 60 {
				id := ids[rng.IntN(len(ids))]
				if rng.IntN(10) == 0 {
					r.put(id, fmt.Sprintf("OK %s %d %d", id, w, i))
				}
				stressOnce(t, r, id, rng.IntN(4) == 0, fmt.Sprintf("%d-%d", w, i))
			}
		}()
	}
	wg.Wait()
	close(stop)
	bg.Wait()

	r.c.mu.Lock()
	defer r.c.mu.Unlock()
	for id, e := range r.c.entries {
		if e.pins != 0 || e.pulls != 0 {
			t.Errorf("%s: pins %d pulls %d", id, e.pins, e.pulls)
		}
		if e.cached && readFile(t, e.etagPath()) != e.etag {
			t.Errorf("%s: etag file disagrees", id)
		}
	}
	if r.c.inflight != 0 {
		t.Errorf("inflight bytes %d", r.c.inflight)
	}
}

func stressOnce(t *testing.T, r *rig, id string, install bool, tag string) {
	e, err := r.c.Pin(id)
	if err != nil {
		t.Error(err)
		return
	}
	defer e.Unpin()
	st, err := e.Refresh(context.Background())
	if err != nil {
		t.Errorf("refresh %s: %v", id, err)
		return
	}
	if b, err := os.ReadFile(st.Path); err != nil || !strings.HasPrefix(string(b), "OK") {
		t.Errorf("pinned copy of %s unreadable: %v", id, err)
	}
	if install {
		work := e.WorkPath()
		if err := os.WriteFile(work, []byte("OK installed "+tag), 0o644); err != nil {
			t.Error(err)
			return
		}
		if err := e.Install(work, "etag-"+tag); err != nil {
			t.Errorf("install %s: %v", id, err)
		}
	}
}
