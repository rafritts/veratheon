package memstore

import (
	"bytes"
	"context"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/storage"
	"github.com/rafritts/veratheon-tyrant/internal/storage/storetest"
)

func TestConformance(t *testing.T) {
	storetest.Run(t, New(), storetest.Options{})
}

func put(t *testing.T, s *Store, key, body string, cond storage.PutCondition) (string, error) {
	t.Helper()
	return s.Put(context.Background(), key, strings.NewReader(body), int64(len(body)), cond)
}

func TestFail(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		op   Op
		call func(*Store) error
	}{
		{OpGet, func(s *Store) error { _, _, err := s.Get(ctx, "k", "", &bytes.Buffer{}); return err }},
		{OpPut, func(s *Store) error { _, err := put(t, s, "k", "new", storage.PutCondition{}); return err }},
		{OpHead, func(s *Store) error { _, err := s.Head(ctx, "k"); return err }},
		{OpCopy, func(s *Store) error { return s.Copy(ctx, "k", "k2", "") }},
		{OpList, func(s *Store) error { _, err := s.List(ctx, ""); return err }},
		{OpDelete, func(s *Store) error { return s.Delete(ctx, "k") }},
		{OpSignGet, func(s *Store) error { _, err := s.SignGet(ctx, "k", time.Minute, ""); return err }},
	}
	for _, tc := range cases {
		t.Run(string(tc.op), func(t *testing.T) {
			s := New()
			etag, _ := put(t, s, "k", "old", storage.PutCondition{})
			s.Fail(tc.op, 2, obs.StoreUnreachable)
			for i := range 2 {
				if err := tc.call(s); obs.CodeOf(err) != obs.StoreUnreachable {
					t.Fatalf("call %d: %v, want injected fault", i, err)
				}
			}
			if obj, err := s.Head(ctx, "k"); err != nil || obj.ETag != etag {
				t.Fatalf("failed call changed the store: %+v %v", obj, err)
			}
			if err := tc.call(s); err != nil {
				t.Fatalf("third call: %v, want success", err)
			}
			if got := s.Count(tc.op); got < 3 {
				t.Fatalf("count = %d", got)
			}
		})
	}
}

func TestFailWithAnyCode(t *testing.T) {
	s := New()
	s.Fail(OpPut, 1, obs.PushRefused)
	_, err := put(t, s, "k", "v", storage.PutCondition{})
	if obs.CodeOf(err) != obs.PushRefused {
		t.Fatalf("got %v", err)
	}
}

func TestLoseReplyOnPutStoresTheObject(t *testing.T) {
	s := New()
	s.LoseReply(OpPut, 1)
	_, err := put(t, s, "k", "v1", storage.PutCondition{IfAbsent: true})
	if obs.CodeOf(err) != obs.StoreUnreachable {
		t.Fatalf("got %v, want StoreUnreachable", err)
	}
	var buf bytes.Buffer
	if _, _, err := s.Get(context.Background(), "k", "", &buf); err != nil || buf.String() != "v1" {
		t.Fatalf("object not stored: %q %v", buf.String(), err)
	}
	// The retry the caller might make is refused, which is why a lost reply
	// must never be read as a refusal.
	_, err = put(t, s, "k", "v1", storage.PutCondition{IfAbsent: true})
	if obs.CodeOf(err) != obs.PushRefused {
		t.Fatalf("retry: %v", err)
	}
}

func TestLoseReplyDoesNotHideARefusal(t *testing.T) {
	s := New()
	_, _ = put(t, s, "k", "v1", storage.PutCondition{})
	s.LoseReply(OpPut, 1)
	_, err := put(t, s, "k", "v2", storage.PutCondition{IfAbsent: true})
	if obs.CodeOf(err) != obs.PushRefused {
		t.Fatalf("got %v, want PushRefused", err)
	}
}

func TestDelayHonoursContext(t *testing.T) {
	s := New()
	s.Delay(OpPut, time.Hour)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	_, err := s.Put(ctx, "k", strings.NewReader("v"), 1, storage.PutCondition{})
	if obs.CodeOf(err) != obs.StoreUnreachable {
		t.Fatalf("got %v", err)
	}
	if _, err := s.Head(context.Background(), "k"); obs.CodeOf(err) != obs.NotFound {
		t.Fatalf("timed-out put stored the object: %v", err)
	}

	s.Delay(OpPut, 10*time.Millisecond)
	start := time.Now()
	if _, err := put(t, s, "k", "v", storage.PutCondition{}); err != nil {
		t.Fatal(err)
	}
	if time.Since(start) < 10*time.Millisecond {
		t.Fatal("delay not applied")
	}
}

// The hook is how a test slips another writer in between a caller's read of
// the etag and its conditional Put.
func TestOnCallInterleavesAWriter(t *testing.T) {
	s := New()
	etag, _ := put(t, s, "k", "base", storage.PutCondition{})
	var fired atomic.Bool
	var seen []Call
	s.OnCall(func(c Call) {
		seen = append(seen, c)
		if c.Op == OpPut && !c.After && fired.CompareAndSwap(false, true) {
			if _, err := put(t, s, "k", "intruder", storage.PutCondition{}); err != nil {
				t.Errorf("intruder: %v", err)
			}
		}
	})
	_, err := put(t, s, "k", "mine", storage.PutCondition{IfMatch: etag})
	if obs.CodeOf(err) != obs.PushRefused {
		t.Fatalf("got %v, want PushRefused", err)
	}
	// Outer before, intruder before, intruder after, outer after.
	if len(seen) != 4 || seen[3].Err == nil || !seen[3].After || seen[2].Err != nil {
		t.Fatalf("hook saw %+v", seen)
	}
	s.Heal()
	var buf bytes.Buffer
	_, _, _ = s.Get(context.Background(), "k", "", &buf)
	if buf.String() != "intruder" {
		t.Fatalf("stored %q", buf.String())
	}
}

func TestHeal(t *testing.T) {
	s := New()
	s.Fail(OpHead, 5, obs.Internal)
	s.Delay(OpHead, time.Hour)
	s.OnCall(func(Call) { t.Error("hook ran after Heal") })
	s.Heal()
	if _, err := s.Head(context.Background(), "k"); obs.CodeOf(err) != obs.NotFound {
		t.Fatalf("got %v", err)
	}
}
