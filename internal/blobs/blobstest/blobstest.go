// Package blobstest is the contract every blobs.Store must keep, run
// against memblobs in unit tests and against Supabase Storage in the
// integration tests.
package blobstest

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"github.com/rafritts/veratheon-tyrant/internal/limits"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/blobs"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

// Run checks the contract under a fresh workspace prefix. client sends the
// signed requests, as a bot or a browser would.
func Run(t *testing.T, s blobs.Store, client *http.Client) {
	ctx := context.Background()
	ws := randomHex(8)
	data := []byte("%PDF-1.4 contract bytes " + randomHex(4))
	sum := sha256.Sum256(data)
	key := blobs.Key(ws, hex.EncodeToString(sum[:]))
	t.Cleanup(func() {
		objs, _ := s.List(ctx, blobs.Prefix(ws))
		for _, o := range objs {
			_ = s.Delete(ctx, o.Key)
		}
	})

	if _, err := s.Head(ctx, key); obs.CodeOf(err) != obs.NotFound {
		t.Fatalf("head of a missing key: want not_found, got %v", err)
	}
	if err := s.Put(ctx, key, bytes.NewReader(data), int64(len(data)), "application/pdf"); err != nil {
		t.Fatalf("put: %v", err)
	}
	// Bytes named by their content are never overwritten; putting them
	// again succeeds.
	if err := s.Put(ctx, key, bytes.NewReader(data), int64(len(data)), "application/pdf"); err != nil {
		t.Fatalf("second put of the same key: %v", err)
	}
	o, err := s.Head(ctx, key)
	if err != nil || o.Size != int64(len(data)) || o.Modified.IsZero() {
		t.Fatalf("head: %+v %v", o, err)
	}
	r, _, err := s.Get(ctx, key)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	got, _ := io.ReadAll(r)
	_ = r.Close()
	if !bytes.Equal(got, data) {
		t.Fatalf("get returned other bytes")
	}

	// A signed upload with a plain PUT, then copy to a content key.
	up := blobs.UploadKey(ws, "u"+randomHex(12))
	lasts := limits.UploadAddressMinutes * time.Minute
	u, err := s.SignPut(ctx, up, 11, "text/plain", lasts)
	if err != nil {
		t.Fatalf("sign put: %v", err)
	}
	if u.Method != http.MethodPut || !u.Expires.After(time.Now()) {
		t.Fatalf("sign put: %+v", u)
	}
	// The limits page states how long an address works; no store may hand
	// out one that lasts longer than it says.
	if u.Expires.After(time.Now().Add(lasts + time.Minute)) {
		t.Fatalf("sign put: the address lasts until %s, past the %s the limits page states", u.Expires.UTC(), lasts)
	}
	req, _ := http.NewRequest(u.Method, u.URL, strings.NewReader("hello world"))
	for _, h := range u.Headers {
		req.Header.Set(h[0], h[1])
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("signed upload: http %d", resp.StatusCode)
	}
	if o, err := s.Head(ctx, up); err != nil || o.Size != 11 {
		t.Fatalf("head of the upload: %+v %v", o, err)
	}
	dst := blobs.Key(ws, strings.Repeat("a", 64))
	if err := s.Copy(ctx, up, dst); err != nil {
		t.Fatalf("copy: %v", err)
	}
	if err := s.Copy(ctx, up, dst); err != nil {
		t.Fatalf("copy over an existing key: %v", err)
	}
	if err := s.Copy(ctx, blobs.UploadKey(ws, "u"+randomHex(12)), blobs.Key(ws, strings.Repeat("b", 64))); obs.CodeOf(err) != obs.NotFound {
		t.Fatalf("copy of a missing key: want not_found, got %v", err)
	}

	// A signed download carries the filename.
	link, exp, err := s.SignGet(ctx, key, time.Minute, "report q3.pdf")
	if err != nil || !exp.After(time.Now()) {
		t.Fatalf("sign get: %v", err)
	}
	resp, err = client.Get(link)
	if err != nil {
		t.Fatal(err)
	}
	got, _ = io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != 200 || !bytes.Equal(got, data) {
		t.Fatalf("signed download: http %d", resp.StatusCode)
	}
	if cd := resp.Header.Get("Content-Disposition"); !strings.Contains(cd, "report q3.pdf") {
		t.Errorf("signed download: Content-Disposition %q names no file", cd)
	}

	objs, err := s.List(ctx, blobs.Prefix(ws))
	if err != nil || len(objs) != 3 {
		t.Fatalf("list: %d objects, %v", len(objs), err)
	}
	for i := 1; i < len(objs); i++ {
		if objs[i-1].Key >= objs[i].Key {
			t.Errorf("list is not in key order")
		}
	}
	if err := s.Delete(ctx, up); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if err := s.Delete(ctx, up); err != nil {
		t.Fatalf("delete of a missing key: %v", err)
	}
	if _, err := s.Head(ctx, up); obs.CodeOf(err) != obs.NotFound {
		t.Fatalf("head after delete: %v", err)
	}
}

func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
