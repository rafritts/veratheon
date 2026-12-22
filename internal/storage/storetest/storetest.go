// Package storetest checks any storage.ObjectStore against the contract in
// package storage. Adapters run it from their own tests; the integration
// tests run it against a real bucket.
package storetest

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/storage"
)

// Options tunes the suite.
type Options struct {
	// LargeSize is the size of the streamed object. Zero means 64 MiB.
	LargeSize int64
	// Writers and Rounds shape the concurrent conditional Put check. Zero
	// means 8 writers for 5 rounds.
	Writers, Rounds int
}

// Run runs every check. All keys live under a fresh random prefix, which is
// emptied afterwards, so a shared bucket can be used.
func Run(t *testing.T, s storage.ObjectStore, opts Options) {
	if opts.LargeSize == 0 {
		opts.LargeSize = 64 << 20
	}
	if opts.Writers == 0 {
		opts.Writers = 8
	}
	if opts.Rounds == 0 {
		opts.Rounds = 5
	}
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	h := &harness{s: s, opts: opts, root: "storetest/" + hex.EncodeToString(b) + "/"}
	t.Cleanup(func() { h.cleanup(t) })

	for _, c := range []struct {
		name string
		fn   func(*testing.T, *harness)
	}{
		{"PutIfAbsent", testPutIfAbsent},
		{"PutIfMatch", testPutIfMatch},
		{"PutIfMatchMissingKey", testPutIfMatchMissing},
		{"PutUnconditional", testPutUnconditional},
		{"PutReadsSizeBytesFromPosition", testPutFromPosition},
		{"PutBothConditionsIsADefect", testPutBothConditions},
		{"Get", testGet},
		{"GetNotFound", testGetNotFound},
		{"Head", testHead},
		{"Copy", testCopy},
		{"CopyIfSrcMatch", testCopyIfSrcMatch},
		{"CopyMissingSource", testCopyMissing},
		{"List", testList},
		{"Delete", testDelete},
		{"SignGet", testSignGet},
		{"LargeObjectStreams", testLarge},
		{"ConcurrentConditionalPuts", testConcurrentPuts},
	} {
		t.Run(c.name, func(t *testing.T) { c.fn(t, h) })
	}
}

type harness struct {
	s    storage.ObjectStore
	opts Options
	root string
}

func (h *harness) key(t *testing.T, name string) string {
	return h.root + strings.ReplaceAll(t.Name(), "/", "_") + "/" + name
}

func ctx(t *testing.T) context.Context {
	c, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	t.Cleanup(cancel)
	return c
}

func (h *harness) put(t *testing.T, key, body string, cond storage.PutCondition) (string, error) {
	t.Helper()
	return h.s.Put(ctx(t), key, strings.NewReader(body), int64(len(body)), cond)
}

func (h *harness) mustPut(t *testing.T, key, body string) string {
	t.Helper()
	etag, err := h.put(t, key, body, storage.PutCondition{})
	if err != nil {
		t.Fatalf("put: %v", err)
	}
	if etag == "" {
		t.Fatal("put returned an empty etag")
	}
	return etag
}

func (h *harness) mustGet(t *testing.T, key string) (storage.Object, string) {
	t.Helper()
	var buf bytes.Buffer
	obj, nm, err := h.s.Get(ctx(t), key, "", &buf)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if nm {
		t.Fatal("get without ifNoneMatch reported notModified")
	}
	return obj, buf.String()
}

func wantCode(t *testing.T, what string, err error, code obs.Code) {
	t.Helper()
	if obs.CodeOf(err) != code {
		t.Fatalf("%s: got %v (code %s), want code %s", what, err, obs.CodeOf(err), code)
	}
}

func (h *harness) cleanup(t *testing.T) {
	c, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	objs, err := h.s.List(c, h.root)
	if err != nil {
		t.Logf("storetest cleanup: list: %v", err)
		return
	}
	for _, o := range objs {
		if err := h.s.Delete(c, o.Key); err != nil {
			t.Logf("storetest cleanup: delete: %v", err)
		}
	}
}

// fetch downloads a signed address over HTTP.
func fetch(t *testing.T, url string) string {
	t.Helper()
	body, _ := fetchWithDisposition(t, url)
	return body
}

// fetchWithDisposition GETs a signed address and returns the body and the
// Content-Disposition it was served with.
func fetchWithDisposition(t *testing.T, url string) (string, string) {
	t.Helper()
	req, err := http.NewRequestWithContext(ctx(t), http.MethodGet, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("signed get: status %d", resp.StatusCode)
	}
	return string(body), resp.Header.Get("Content-Disposition")
}

// race runs one round of the concurrent check: every writer tries a
// conditional Put at once, and exactly one may win.
func (h *harness) race(t *testing.T, key string, round int, cond storage.PutCondition) string {
	t.Helper()
	var (
		wg      sync.WaitGroup
		start   = make(chan struct{})
		mu      sync.Mutex
		winners []string
		etag    string
	)
	for w := range h.opts.Writers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			body := fmt.Sprintf("round %d writer %d", round, w)
			<-start
			e, err := h.s.Put(ctx(t), key, strings.NewReader(body), int64(len(body)), cond)
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil:
				winners = append(winners, body)
				etag = e
			case obs.CodeOf(err) != obs.PushRefused:
				t.Errorf("round %d writer %d: got %v, want success or %s", round, w, err, obs.PushRefused)
			}
		}()
	}
	close(start)
	wg.Wait()
	if len(winners) != 1 {
		t.Fatalf("round %d: %d writers won, want exactly 1", round, len(winners))
	}
	obj, got := h.mustGet(t, key)
	if got != winners[0] || obj.ETag != etag {
		t.Fatalf("round %d: stored object is not the winner's", round)
	}
	return etag
}
