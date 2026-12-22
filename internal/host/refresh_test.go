package host

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/storage/memstore"
)

func TestColdPull(t *testing.T) {
	r := newRig(t, nil)
	etag := r.put("ws1", "OK one")
	st := r.pulled("ws1")
	if !st.Exists || st.Stale || st.ETag != etag || st.Size != 6 {
		t.Fatalf("unexpected state %+v", st)
	}
	if got := readFile(t, st.Path); got != "OK one" {
		t.Fatalf("content %q", got)
	}
	if got := readFile(t, filepath.Join(r.dir, "ws1", "etag")); got != etag {
		t.Fatalf("etag file %q, want %q", got, etag)
	}
}

func TestUnchangedRefreshDoesNotDownload(t *testing.T) {
	r := newRig(t, nil)
	r.put("ws1", "OK one")
	e := r.pin("ws1")
	defer e.Unpin()
	first := r.refresh(e)
	before, _ := os.Stat(first.Path)
	second := r.refresh(e)
	after, _ := os.Stat(second.Path)
	if second != first {
		t.Fatalf("state changed: %+v vs %+v", first, second)
	}
	if !os.SameFile(before, after) {
		t.Fatal("an unchanged refresh replaced the file")
	}
	if n := r.store.Count(memstore.OpGet); n != 2 {
		t.Fatalf("want 2 conditional gets, got %d", n)
	}
}

func TestChangedRefreshKeepsOpenHandles(t *testing.T) {
	r := newRig(t, nil)
	r.put("ws1", "OK old")
	e := r.pin("ws1")
	defer e.Unpin()
	st := r.refresh(e)
	f, err := os.Open(st.Path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()

	etag := r.put("ws1", "OK new and longer")
	st = r.refresh(e)
	if st.ETag != etag || readFile(t, st.Path) != "OK new and longer" {
		t.Fatalf("not replaced: %+v", st)
	}
	buf := make([]byte, 64)
	n, _ := f.ReadAt(buf, 0)
	if string(buf[:n]) != "OK old" {
		t.Fatalf("handle opened before the refresh reads %q", buf[:n])
	}
}

func TestSingleFlight(t *testing.T) {
	r := newRig(t, nil)
	r.put("ws1", "OK one")
	g := newGate(r.store)
	e := r.pin("ws1")
	defer e.Unpin()

	const n = 20
	var wg sync.WaitGroup
	states := make([]State, n)
	errs := make([]error, n)
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			states[i], errs[i] = e.Refresh(context.Background())
		}()
	}
	waitFor(t, "every caller to join", func() bool { return waiters(r.c, e) == n })
	close(g.open)
	wg.Wait()
	for i := range n {
		if errs[i] != nil || !states[i].Exists {
			t.Fatalf("caller %d: %+v %v", i, states[i], errs[i])
		}
	}
	if got := r.store.Count(memstore.OpGet); got != 1 {
		t.Fatalf("want one get, got %d", got)
	}
}

func TestCallerGivingUpDoesNotFailOthers(t *testing.T) {
	r := newRig(t, nil)
	r.put("ws1", "OK one")
	g := newGate(r.store)
	e := r.pin("ws1")
	defer e.Unpin()

	ctx, cancel := context.WithCancel(context.Background())
	quit := make(chan error)
	go func() { _, err := e.Refresh(ctx); quit <- err }()
	stay := make(chan State)
	go func() { st, _ := e.Refresh(context.Background()); stay <- st }()
	waitFor(t, "both callers", func() bool { return waiters(r.c, e) == 2 })
	cancel()
	wantCode(t, <-quit, obs.Timeout)
	close(g.open)
	if st := <-stay; !st.Exists {
		t.Fatalf("remaining caller got %+v", st)
	}
}

func TestMaxPulls(t *testing.T) {
	r := newRig(t, func(c *Config) { c.MaxPulls = 2 })
	g := newGate(r.store)
	ids := []string{"a", "b", "c", "d", "e", "f"}
	var wg sync.WaitGroup
	for _, id := range ids {
		r.put(id, "OK "+id)
		e := r.pin(id)
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer e.Unpin()
			if _, err := e.Refresh(context.Background()); err != nil {
				t.Error(err)
			}
		}()
	}
	waitFor(t, "two pulls running", func() bool { a, _ := g.counts(); return a == 2 })
	time.Sleep(20 * time.Millisecond)
	if _, m := g.counts(); m != 2 {
		t.Fatalf("max concurrent pulls %d", m)
	}
	if p := r.c.Snapshot().PullsInFlight; p != 2 {
		t.Fatalf("snapshot reports %d pulls", p)
	}
	close(g.open)
	wg.Wait()
	if _, m := g.counts(); m > 2 {
		t.Fatalf("max concurrent pulls %d", m)
	}
}

func TestStaleWhenStoreUnreachable(t *testing.T) {
	r := newRig(t, nil)
	etag := r.put("ws1", "OK one")
	r.pulled("ws1")
	r.put("ws1", "OK two")
	r.store.Fail(memstore.OpGet, 1, obs.StoreUnreachable)
	e := r.pin("ws1")
	defer e.Unpin()
	st, err := e.Refresh(context.Background())
	if err != nil || !st.Stale || st.ETag != etag || readFile(t, st.Path) != "OK one" {
		t.Fatalf("want the stale copy, got %+v %v", st, err)
	}

	r.put("ws2", "OK")
	r.store.Fail(memstore.OpGet, 1, obs.StoreUnreachable)
	cold := r.pin("ws2")
	defer cold.Unpin()
	_, err = cold.Refresh(context.Background())
	wantCode(t, err, obs.StoreUnreachable)
}

func TestMissingObject(t *testing.T) {
	r := newRig(t, nil)
	st := r.pulled("nofile")
	if st.Exists || st.Path != "" {
		t.Fatalf("want not existing, got %+v", st)
	}

	// A copy whose object has gone is removed.
	r.put("ws1", "OK one")
	st = r.pulled("ws1")
	if err := r.store.Delete(context.Background(), "workspaces/ws1/current.sqlite"); err != nil {
		t.Fatal(err)
	}
	if got := r.pulled("ws1"); got.Exists {
		t.Fatalf("want not existing, got %+v", got)
	}
	if exists(st.Path) {
		t.Fatal("copy of a missing object left on disk")
	}
}

func TestVerifyFailureKeepsOldCopy(t *testing.T) {
	r := newRig(t, nil)
	etag := r.put("ws1", "OK good")
	good := r.pulled("ws1")
	r.put("ws1", "BAD")
	e := r.pin("ws1")
	defer e.Unpin()
	_, err := e.Refresh(context.Background())
	wantCode(t, err, obs.WorkspaceDamaged)
	if readFile(t, good.Path) != "OK good" || readFile(t, filepath.Join(r.dir, "ws1", "etag")) != etag {
		t.Fatal("the old copy was touched")
	}
	des, _ := os.ReadDir(filepath.Join(r.dir, "ws1"))
	if len(des) != 2 {
		t.Fatalf("leftover files: %v", des)
	}
	if s := r.c.Snapshot(); s.InFlightBytes != 0 || s.Workspaces[0].ETag != etag {
		t.Fatalf("snapshot after a refused pull: %+v", s)
	}
}

func TestInstall(t *testing.T) {
	r := newRig(t, nil)
	e := r.pin("ws1")
	defer e.Unpin()
	work := e.WorkPath()
	if err := os.WriteFile(work, []byte("OK built"), 0o644); err != nil {
		t.Fatal(err)
	}
	etag := r.put("ws1", "OK built")
	if err := e.Install(work, etag); err != nil {
		t.Fatal(err)
	}
	st := r.refresh(e)
	if st.ETag != etag || readFile(t, st.Path) != "OK built" || exists(work) {
		t.Fatalf("after install: %+v", st)
	}
	if n := r.store.Count(memstore.OpGet); n != 1 {
		t.Fatalf("installed copy was downloaded again (%d gets)", n)
	}
	if err := e.Install("/elsewhere/file", "x"); obs.CodeOf(err) != obs.Internal {
		t.Fatalf("install from outside the entry: %v", err)
	}
}

// A pull that was sent before an Install must not land over it.
func TestInstallDuringPullWins(t *testing.T) {
	r := newRig(t, nil)
	r.put("ws1", "OK pulled")
	g := newGate(r.store)
	e := r.pin("ws1")
	defer e.Unpin()
	done := make(chan State)
	go func() { st, _ := e.Refresh(context.Background()); done <- st }()
	waitFor(t, "the pull to start", func() bool { a, _ := g.counts(); return a == 1 })

	work := e.WorkPath()
	if err := os.WriteFile(work, []byte("OK installed"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := e.Install(work, "etag-installed"); err != nil {
		t.Fatal(err)
	}
	close(g.open)
	st := <-done
	if st.ETag != "etag-installed" || readFile(t, st.Path) != "OK installed" {
		t.Fatalf("pull overwrote the install: %+v", st)
	}
}

func TestRefreshAfterClose(t *testing.T) {
	r := newRig(t, nil)
	e := r.pin("ws1")
	defer e.Unpin()
	r.c.Close()
	_, err := e.Refresh(context.Background())
	wantCode(t, err, obs.ShuttingDown)
}
