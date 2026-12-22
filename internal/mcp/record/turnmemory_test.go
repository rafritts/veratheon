//go:build !race

// The race detector changes what the heap holds; this measures it without.

package record

import (
	"context"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/sqlite"
	"github.com/rafritts/veratheon-tyrant/internal/storage/memstore"
)

// liveDuring runs f and returns the most the Go heap held live above what
// it held before, sampled after a collection every few milliseconds, less
// what the in-memory object store holds (on a machine, files are in the
// object store, not in the process).
func liveDuring(store *memstore.Store, f func()) int64 {
	stored := func() int64 {
		objs, _ := store.List(context.Background(), "")
		n := int64(0)
		for _, o := range objs {
			n += o.Size
		}
		return n
	}
	var ms runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&ms)
	base := int64(ms.HeapAlloc) - stored()
	var peak atomic.Int64
	stop := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		var m runtime.MemStats
		for {
			select {
			case <-stop:
				return
			default:
			}
			runtime.GC()
			runtime.ReadMemStats(&m)
			if v := int64(m.HeapAlloc) - stored() - base; v > peak.Load() {
				peak.Store(v)
			}
			time.Sleep(time.Millisecond)
		}
	}()
	f()
	close(stop)
	wg.Wait()
	return peak.Load()
}

// What one SQL turn holds live in the Go heap, at the largest rows and
// answers the limits allow, stays within what the turn takes from the
// machine's memory budget (sqlite.TurnBytes, and more for a row wider than
// a stored value).
func TestOneTurnHoldsNoMoreThanItsBudget(t *testing.T) {
	e := newEnv(t)
	want(t, e.sql(e.fin, `CREATE TABLE fin_b (b TEXT)`, "request_id", "c"), "ok")
	want(t, e.sql(e.fin, `WITH RECURSIVE r(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM r WHERE i<4) INSERT INTO fin_b (b) SELECT printf('%.*c', 3900000, 'q') FROM r`, "request_id", "f"), "ok")
	cases := []struct {
		name, sql string
		wide      int64
	}{
		{"60 rows of 3.9 MB", `WITH RECURSIVE r(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM r WHERE i<60) SELECT i, zeroblob(3900000) b FROM r`, 0},
		{"4 rows of 3.9 MB text", `WITH RECURSIVE r(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM r WHERE i<4) SELECT i, printf('%.*c', 3900000, 'x') t FROM r`, 0},
		{"a 16 MB row", `SELECT zeroblob(3900000), zeroblob(3900000), zeroblob(3900000), zeroblob(3900000)`, 4 * 3900000},
		{"200 rows of 160 KB", `WITH RECURSIVE r(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM r WHERE i<200) SELECT i, printf('%.*c', 80000, 'y') t, printf('%.*c', 80000, 'z') u FROM r`, 0},
		{"100,000 small rows", `WITH RECURSIVE r(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM r WHERE i<100000) SELECT i, i*2, 'abc', i||'x' FROM r`, 0},
		{"RETURNING 4 rows of 3.9 MB", `WITH RECURSIVE r(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM r WHERE i<4) INSERT INTO fin_b (b) SELECT printf('%.*c', 3900000, 'q') FROM r RETURNING b`, 0},
		{"UPDATE of 15 MB of rows", `UPDATE fin_b SET b = b || 'x' WHERE length(b) > 0`, 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			// A dry run does all a change does but upload the file, which
			// the in-memory store would hold in this process.
			got := liveDuring(e.store, func() { e.sql(e.fin, c.sql, "request_id", c.name, "dry_run", true) })
			t.Logf("%s: %d MiB live", c.name, got>>20)
			// A row wider than a stored value takes more as it goes
			// (wideCopies times its size). The sampler collects while the
			// turn runs, and what the turn allocates during a collection
			// counts as live: on a slow machine that reads up to twice as
			// high (CI: 55 MiB for an UPDATE that reads 20 MiB on a fast
			// one), so the bound is twice the reservation. It still finds
			// a holder of the size this test was written for (16 MB of
			// kept rows held 110 MiB live).
			budget := 2 * (int64(sqlite.TurnBytes) + c.wide*wideCopies)
			if got > budget {
				t.Fatalf("held %d MiB live, more than the turn took (%d MiB)", got>>20, budget>>20)
			}
		})
	}
}
