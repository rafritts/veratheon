package retention

import (
	"bytes"
	"context"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/checkout"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/storage"
	"github.com/rafritts/veratheon-tyrant/internal/storage/memlock"
	"github.com/rafritts/veratheon-tyrant/internal/storage/memstore"
)

var garbage = bytes.Repeat([]byte("not a database "), 512)

func overwrite(t *testing.T, store *memstore.Store, key string, data []byte) {
	t.Helper()
	if _, err := store.Put(context.Background(), key, bytes.NewReader(data), int64(len(data)), storage.PutCondition{}); err != nil {
		t.Fatal(err)
	}
}

// history writes v1, then v2 two hours later, then v3 two hours after that.
// Each write leaves an hourly copy of the file it produced, so the newest
// copy holds v1, v2 and v3.
func history(t *testing.T, store *memstore.Store, clk *clock) *checkout.Manager {
	m := machine(t, store, memlock.New(nil), clk)
	mustWrite(t, m, add("v1"))
	clk.Advance(2 * time.Hour)
	mustWrite(t, m, add("v2"))
	clk.Advance(2 * time.Hour)
	mustWrite(t, m, add("v3"))
	return m
}

func TestADamagedFileIsSetAsideAndTheNewestGoodCopyRestored(t *testing.T) {
	store, clk := memstore.New(), newClock()
	history(t, store, clk)
	// A fresh machine: the one that wrote would serve its own copy.
	m := machine(t, store, nil, clk)
	overwrite(t, store, storage.CurrentKey(ws), garbage)

	if _, err := readNames(m); obs.CodeOf(err) != obs.WorkspaceDamaged {
		t.Fatalf("a damaged file is not served: %v", err)
	}
	al := &alerts{}
	r := restorer(t, store, memlock.New(nil), clk, al)
	r.OnDamaged(context.Background(), ws)
	r.OnDamaged(context.Background(), ws) // a second report while repairing starts nothing
	r.Wait()

	if got := names(t, m); !slices.Equal(got, []string{"v1", "v2", "v3"}) {
		t.Fatalf("want the newest retained copy, got %v", got)
	}
	set, _ := store.List(context.Background(), "damaged/"+ws+"/")
	if len(set) != 1 || set[0].Size != int64(len(garbage)) {
		t.Fatalf("the damaged file is kept under damaged/: %+v", set)
	}
	if got := al.list(); !slices.Equal(got, []string{AlertDamaged + " " + ws}) {
		t.Fatalf("alerts: %v", got)
	}
	if err := r.Refuse(ws); err != nil {
		t.Fatalf("served again once repaired: %v", err)
	}
	mustWrite(t, m, add("after"))
}

func TestRepairSkipsRetainedCopiesThatAreDamagedToo(t *testing.T) {
	store, clk := memstore.New(), newClock()
	history(t, store, clk)
	copies, _ := List(context.Background(), store, ws)
	overwrite(t, store, copies[0].Key, garbage) // the newest hourly
	overwrite(t, store, storage.CurrentKey(ws), garbage)

	r := restorer(t, store, nil, clk, &alerts{})
	if err := r.Repair(context.Background(), ws); err != nil {
		t.Fatal(err)
	}
	if got := names(t, machine(t, store, nil, clk)); !slices.Equal(got, []string{"v1", "v2"}) {
		t.Fatalf("want the older good copy, got %v", got)
	}
}

func TestRepairWithNoGoodCopy(t *testing.T) {
	store, clk := memstore.New(), newClock()
	m := machine(t, store, nil, clk)
	mustWrite(t, m, add("v1"))
	copies, _ := List(context.Background(), store, ws)
	if len(copies) == 0 {
		t.Fatal("the first write leaves copies")
	}
	for _, c := range copies {
		overwrite(t, store, c.Key, garbage)
	}
	overwrite(t, store, storage.CurrentKey(ws), garbage)

	al := &alerts{}
	r := restorer(t, store, nil, clk, al)
	if err := r.Repair(context.Background(), ws); obs.CodeOf(err) != obs.WorkspaceDamaged {
		t.Fatalf("want workspace_damaged, got %v", err)
	}
	if got := al.list(); !slices.Equal(got, []string{AlertDamagedUnrestored + " " + ws}) {
		t.Fatalf("alerts: %v", got)
	}
	// In the background: a failed repair backs off, so a second report
	// within the backoff downloads nothing.
	r.OnDamaged(context.Background(), ws)
	r.Wait()
	gets := store.Count(memstore.OpGet)
	r.OnDamaged(context.Background(), ws)
	r.Wait()
	if store.Count(memstore.OpGet) != gets {
		t.Fatal("a repair inside the backoff must not start")
	}
}

func TestRepairOfAFileThatIsFineChangesNothing(t *testing.T) {
	store, clk := memstore.New(), newClock()
	history(t, store, clk)
	before, _ := store.Head(context.Background(), storage.CurrentKey(ws))
	al := &alerts{}
	if err := restorer(t, store, nil, clk, al).Repair(context.Background(), ws); err != nil {
		t.Fatal(err)
	}
	after, _ := store.Head(context.Background(), storage.CurrentKey(ws))
	set, _ := store.List(context.Background(), "damaged/")
	if before.ETag != after.ETag || len(set) != 0 || len(al.list()) != 0 {
		t.Fatal("a report that does not hold up must change nothing")
	}
}

func TestRepairWhileTheStoreIsDown(t *testing.T) {
	store, clk := memstore.New(), newClock()
	history(t, store, clk)
	overwrite(t, store, storage.CurrentKey(ws), garbage)
	store.Fail(memstore.OpGet, 1, obs.StoreUnreachable)
	r := restorer(t, store, nil, clk, &alerts{})
	if err := r.Repair(context.Background(), ws); obs.CodeOf(err) != obs.StoreUnreachable {
		t.Fatalf("want store_unreachable, got %v", err)
	}
	if err := r.Repair(context.Background(), ws); err != nil {
		t.Fatalf("the next attempt repairs: %v", err)
	}
}

// When the damage was in the file as accepted, the routine copy made of it
// is the same bytes. Repair skips it by etag without downloading it.
func TestRepairSkipsACopyIdenticalToTheDamagedFile(t *testing.T) {
	store, clk := memstore.New(), newClock()
	history(t, store, clk)
	copies, _ := List(context.Background(), store, ws)
	overwrite(t, store, copies[0].Key, garbage)
	overwrite(t, store, storage.CurrentKey(ws), garbage)
	cur, _ := store.Head(context.Background(), storage.CurrentKey(ws))
	newest, _ := store.Head(context.Background(), copies[0].Key)
	if cur.ETag != newest.ETag {
		t.Fatal("test setup: the newest copy must be byte for byte the damaged file")
	}

	var fetched atomic.Bool
	store.OnCall(func(c memstore.Call) {
		if c.Op == memstore.OpGet && c.Key == copies[0].Key {
			fetched.Store(true)
		}
	})
	err := restorer(t, store, nil, clk, &alerts{}).Repair(context.Background(), ws)
	store.OnCall(nil)
	if err != nil {
		t.Fatal(err)
	}
	if fetched.Load() {
		t.Fatal("a copy identical to the damaged file must not be downloaded")
	}
	if got := names(t, machine(t, store, nil, clk)); !slices.Equal(got, []string{"v1", "v2"}) {
		t.Fatalf("want the older good copy, got %v", got)
	}
}
