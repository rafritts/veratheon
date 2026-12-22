package retention

import (
	"bytes"
	"context"
	"testing"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/storage"
	"github.com/rafritts/veratheon-tyrant/internal/storage/memstore"
)

var pruneNow = time.Date(2026, 3, 31, 12, 0, 0, 0, time.UTC)

func putKeys(t *testing.T, store *memstore.Store, keys ...string) {
	t.Helper()
	for _, k := range keys {
		if _, err := store.Put(context.Background(), k, bytes.NewReader([]byte("x")), 1, storage.PutCondition{}); err != nil {
			t.Fatal(err)
		}
	}
}

func assertKept(t *testing.T, store *memstore.Store, keep, drop []string) {
	t.Helper()
	for _, k := range keep {
		if _, err := store.Head(context.Background(), k); err != nil {
			t.Errorf("%s should be kept: %v", k, err)
		}
	}
	for _, k := range drop {
		if _, err := store.Head(context.Background(), k); obs.CodeOf(err) != obs.NotFound {
			t.Errorf("%s should be pruned: %v", k, err)
		}
	}
}

func TestPruneAll(t *testing.T) {
	ago := func(d time.Duration) time.Time { return pruneNow.Add(-d) }
	const day = 24 * time.Hour
	keep := []string{
		storage.HistoryKey(storage.Hourly, ws, ago(47*time.Hour)),
		storage.HistoryKey(storage.Daily, ws, ago(29*day)),
		storage.HistoryKey(storage.Marked, ws, ago(29*day)),
		storage.CurrentKey(ws),
		// A workspace not written for months keeps its newest copy, of
		// whatever kind, and only that.
		storage.HistoryKey(storage.Hourly, "idle", ago(90*day)),
		"damaged/" + ws + "/20200101T000000Z.sqlite",
	}
	drop := []string{
		storage.HistoryKey(storage.Hourly, ws, ago(49*time.Hour)),
		storage.HistoryKey(storage.Daily, ws, ago(31*day)),
		storage.HistoryKey(storage.Marked, ws, ago(31*day)),
		storage.HistoryKey(storage.Daily, "idle", ago(91*day)),
		storage.HistoryKey(storage.Marked, "idle", ago(120*day)),
	}
	store := memstore.New()
	putKeys(t, store, append(append([]string{}, keep...), drop...)...)

	rep, err := PruneAll(context.Background(), store, pruneNow)
	if err != nil || rep.Deleted != len(drop) || rep.Workspaces != 2 {
		t.Fatalf("got %+v, %v; want %d deleted over 2 workspaces", rep, err, len(drop))
	}
	assertKept(t, store, keep, drop)

	// Run again: safe to repeat, and the newest copy still stands.
	if rep, err = PruneAll(context.Background(), store, pruneNow.Add(365*day)); err != nil || rep.Deleted != 2 {
		t.Fatalf("second run: %+v, %v; want the two copies of ws not newest", rep, err)
	}
	assertKept(t, store, []string{storage.HistoryKey(storage.Hourly, "idle", ago(90*day)),
		storage.HistoryKey(storage.Hourly, ws, ago(47*time.Hour))}, nil)
}

// A listing that fails deletes nothing, whichever kind it was: the copies
// it would have shown might include the newest.
func TestPruneAllDeletesNothingWhenAListingFails(t *testing.T) {
	for _, kind := range Kinds {
		t.Run(string(kind), func(t *testing.T) {
			store := memstore.New()
			old := []string{
				storage.HistoryKey(storage.Hourly, ws, pruneNow.Add(-100*24*time.Hour)),
				storage.HistoryKey(storage.Daily, ws, pruneNow.Add(-100*24*time.Hour+time.Hour)),
				storage.HistoryKey(storage.Marked, ws, pruneNow.Add(-100*24*time.Hour+2*time.Hour)),
			}
			putKeys(t, store, old...)
			store.OnCall(func(c memstore.Call) {
				if c.Op == memstore.OpList && !c.After && c.Key == "history/"+string(kind)+"/" {
					store.Fail(memstore.OpList, 1, obs.StoreUnreachable)
				}
			})
			rep, err := PruneAll(context.Background(), store, pruneNow)
			if obs.CodeOf(err) != obs.StoreUnreachable || rep.Deleted != 0 || store.Count(memstore.OpDelete) != 0 {
				t.Fatalf("got %+v, %v, %d deletes; want the failure and nothing deleted", rep, err, store.Count(memstore.OpDelete))
			}
			store.OnCall(nil)
			assertKept(t, store, old, nil)
		})
	}
}
