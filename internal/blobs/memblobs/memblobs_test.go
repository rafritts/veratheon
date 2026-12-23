package memblobs_test

import (
	"bytes"
	"context"
	"net/http/httptest"
	"testing"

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
