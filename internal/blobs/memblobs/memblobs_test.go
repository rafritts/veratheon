package memblobs_test

import (
	"bytes"
	"context"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/blobs"
	"github.com/rafritts/veratheon-tyrant/internal/blobs/blobstest"
	"github.com/rafritts/veratheon-tyrant/internal/blobs/memblobs"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

func TestContract(t *testing.T) {
	s := memblobs.New()
	srv := httptest.NewServer(s.Handler())
	defer srv.Close()
	s.SetBase(srv.URL)
	blobstest.Run(t, s, srv.Client())
}

func TestFaults(t *testing.T) {
	s := memblobs.New()
	s.Fail(memblobs.OpPut, 1, obs.StoreUnreachable)
	ctx := context.Background()
	if err := s.Put(ctx, "w/k", bytes.NewReader([]byte("x")), 1, ""); obs.CodeOf(err) != obs.StoreUnreachable {
		t.Fatalf("want an injected failure, got %v", err)
	}
	if err := s.Put(ctx, "w/k", bytes.NewReader([]byte("x")), 1, ""); err != nil {
		t.Fatalf("the fault is used up: %v", err)
	}
	if s.Count(memblobs.OpPut) != 2 {
		t.Fatalf("count %d", s.Count(memblobs.OpPut))
	}
	s.SetMaxSize(1)
	if err := s.Put(ctx, "w/big", bytes.NewReader([]byte("xy")), 2, ""); obs.CodeOf(err) != obs.TooLarge {
		t.Fatalf("over the size limit: %v", err)
	}
}

func TestSweep(t *testing.T) {
	now := time.Date(2026, 11, 26, 9, 0, 0, 0, time.UTC)
	s := memblobs.New()
	s.SetClock(func() time.Time { return now })
	ctx := context.Background()
	kept, old, fresh := strings.Repeat("a", 64), strings.Repeat("b", 64), strings.Repeat("c", 64)
	for _, k := range []string{blobs.Key("w", kept), blobs.Key("w", old), blobs.Key("w", fresh), blobs.UploadKey("w", "u000000000000000000000001"), blobs.Key("other", old)} {
		if err := s.Put(ctx, k, bytes.NewReader([]byte("x")), 1, ""); err != nil {
			t.Fatal(err)
		}
	}
	long := now.Add(-blobs.OrphanAge - time.Hour)
	s.Age(blobs.Key("w", kept), long)
	s.Age(blobs.Key("w", old), long)
	s.Age(blobs.UploadKey("w", "u000000000000000000000001"), long)
	s.Age(blobs.Key("other", old), long)

	n, err := blobs.Sweep(ctx, s, "w", map[string]bool{kept: true}, now)
	if err != nil || n != 2 {
		t.Fatalf("swept %d, %v", n, err)
	}
	want := []string{blobs.Key("other", old), blobs.Key("w", kept), blobs.Key("w", fresh)}
	if got := s.Keys(); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("left %v, want %v", got, want)
	}

	s.Fail(memblobs.OpList, 1, obs.StoreUnreachable)
	if _, err := blobs.Sweep(ctx, s, "w", nil, now); obs.CodeOf(err) != obs.StoreUnreachable {
		t.Fatalf("a failed listing deletes nothing and says so: %v", err)
	}
}
