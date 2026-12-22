package retention

import (
	"context"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/sqlite"
	"github.com/rafritts/veratheon-tyrant/internal/storage"
	"github.com/rafritts/veratheon-tyrant/internal/storage/memlock"
	"github.com/rafritts/veratheon-tyrant/internal/storage/memstore"
)

func TestCopiesDue(t *testing.T) {
	db, err := sqlite.OpenWork(filepath.Join(t.TempDir(), "w.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	conn, err := db.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()

	due := CopiesDue(testMeta)
	t0 := time.Date(2026, 3, 1, 9, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		name  string
		at    time.Time
		wants []storage.HistoryKind
	}{
		{"never asked", t0, []storage.HistoryKind{storage.Hourly, storage.Daily}},
		{"half an hour later", t0.Add(30 * time.Minute), nil},
		{"exactly an hour is not over an hour", t0.Add(time.Hour), nil},
		{"over an hour", t0.Add(61 * time.Minute), []storage.HistoryKind{storage.Hourly}},
		{"an hour after that", t0.Add(2*time.Hour + 2*time.Minute), []storage.HistoryKind{storage.Hourly}},
		{"over a day after the first", t0.Add(25 * time.Hour), []storage.HistoryKind{storage.Hourly, storage.Daily}},
	} {
		got, err := due(ctx, conn, c.at)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(got, c.wants) {
			t.Fatalf("%s: want %v, got %v", c.name, c.wants, got)
		}
	}
}

// Routine copies are of the file just accepted, so each holds the write
// that made it due, a brand-new workspace's first write included.
func TestCopiesAreMadeAndListed(t *testing.T) {
	store, clk := memstore.New(), newClock()
	m := machine(t, store, nil, clk)
	t0 := clk.Now()
	mustWrite(t, m, add("a")) // hourly and daily copies holding "a"
	clk.Advance(2 * time.Hour)
	mustWrite(t, m, add("b")) // an hourly copy holding "a" and "b"
	clk.Advance(10 * time.Minute)
	mustWrite(t, m, add("c")) // nothing due

	copies, err := List(context.Background(), store, ws)
	if err != nil {
		t.Fatal(err)
	}
	want := []struct {
		kind  storage.HistoryKind
		at    time.Time
		names []string
	}{
		{storage.Hourly, t0.Add(2 * time.Hour), []string{"a", "b"}},
		{storage.Hourly, t0, []string{"a"}},
		{storage.Daily, t0, []string{"a"}},
	}
	if len(copies) != len(want) {
		t.Fatalf("want %d copies, got %+v", len(want), copies)
	}
	for i, w := range want {
		c := copies[i]
		if c.Kind != w.kind || !c.At.Equal(w.at) || c.Size == 0 {
			t.Fatalf("copy %d: want %s at %v with a size, got %+v", i, w.kind, w.at, c)
		}
		if got := copyNames(t, store, c.Key); !slices.Equal(got, w.names) {
			t.Fatalf("copy %d holds %v, want %v", i, got, w.names)
		}
	}
}

func TestRestoreLeavesEveryMachineCorrect(t *testing.T) {
	store, clk, lock := memstore.New(), newClock(), memlock.New(nil)
	a := machine(t, store, lock, clk)
	b := machine(t, store, lock, clk)
	t0 := clk.Now()
	mustWrite(t, a, add("v1")) // hourly copy holds v1
	clk.Advance(2 * time.Hour)
	mustWrite(t, a, add("v2")) // hourly copy holds v1, v2
	if got := names(t, b); !slices.Equal(got, []string{"v1", "v2"}) {
		t.Fatalf("b caches the current file: %v", got)
	}
	clk.Advance(time.Minute)
	mustWrite(t, b, add("v3"))

	r := restorer(t, store, lock, clk, &alerts{})
	marked, err := r.Restore(context.Background(), ws, copyAt(t, store, storage.Hourly, t0))
	if err != nil {
		t.Fatal(err)
	}
	if lock.Holder(ws) != "" {
		t.Fatal("restore must release the lock")
	}
	if got := names(t, a); !slices.Equal(got, []string{"v1"}) {
		t.Fatalf("a after restore: %v", got)
	}
	if got := names(t, b); !slices.Equal(got, []string{"v1"}) {
		t.Fatalf("b after restore: %v", got)
	}
	// Writes build on the restored file, on either machine.
	mustWrite(t, b, add("v4"))
	if got := names(t, a); !slices.Equal(got, []string{"v1", "v4"}) {
		t.Fatalf("a after a write on b: %v", got)
	}
	// What was current before the restore is kept and can be restored.
	if _, err := r.Restore(context.Background(), ws, marked); err != nil {
		t.Fatal(err)
	}
	if got := names(t, a); !slices.Equal(got, []string{"v1", "v2", "v3"}) {
		t.Fatalf("restoring the marked copy brings back what was current: %v", got)
	}
}

func TestRestoreRefusesAnotherWorkspacesKey(t *testing.T) {
	store, clk := memstore.New(), newClock()
	r := restorer(t, store, nil, clk, &alerts{})
	for _, key := range []string{
		storage.HistoryKey(storage.Hourly, "other", clk.Now()),
		storage.CurrentKey(ws),
		storage.HistoryPrefix(storage.Daily, ws) + "../../other/x.sqlite",
		"history/hourly/" + ws + "/not-a-time.sqlite",
	} {
		if _, err := r.Restore(context.Background(), ws, key); obs.CodeOf(err) != obs.BadRequest {
			t.Fatalf("%s: want bad_request, got %v", key, err)
		}
	}
}

// Without the lock a write can land between the restore's mark and its
// replacement. It must end up in a marked copy, not vanish.
func TestRestoreNeverDiscardsAWriteThatSlipsIn(t *testing.T) {
	store, clk := memstore.New(), newClock()
	a := machine(t, store, nil, clk)
	b := machine(t, store, nil, clk)
	t0 := clk.Now()
	mustWrite(t, a, add("v1"))
	clk.Advance(2 * time.Hour)
	mustWrite(t, a, add("v2"))
	oldest := copyAt(t, store, storage.Hourly, t0) // holds v1

	slipped := false
	store.OnCall(func(c memstore.Call) {
		if c.Op == memstore.OpPut && !c.After && c.Key == storage.CurrentKey(ws) && !slipped {
			slipped = true
			clk.Advance(time.Second)
			mustWrite(t, b, add("slipped"))
			clk.Advance(time.Second)
		}
	})
	r := restorer(t, store, nil, clk, &alerts{})
	marked, err := r.Restore(context.Background(), ws, oldest)
	store.OnCall(nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := names(t, a); !slices.Equal(got, []string{"v1"}) {
		t.Fatalf("after restore: %v", got)
	}
	if _, err := r.Restore(context.Background(), ws, marked); err != nil {
		t.Fatal(err)
	}
	if got := names(t, a); !slices.Equal(got, []string{"slipped", "v1", "v2"}) {
		t.Fatalf("the write that slipped in must be in the marked copy: %v", got)
	}
}
