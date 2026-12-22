package storetest

import (
	"bytes"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/storage"
)

func testPutIfAbsent(t *testing.T, h *harness) {
	k := h.key(t, "obj")
	etag, err := h.put(t, k, "first", storage.PutCondition{IfAbsent: true})
	if err != nil {
		t.Fatalf("first IfAbsent put: %v", err)
	}
	_, err = h.put(t, k, "second", storage.PutCondition{IfAbsent: true})
	wantCode(t, "IfAbsent put over an existing key", err, obs.PushRefused)
	obj, body := h.mustGet(t, k)
	if body != "first" || obj.ETag != etag {
		t.Fatalf("refused put changed the object: body %q etag %s want %s", body, obj.ETag, etag)
	}
}

func testPutIfMatch(t *testing.T, h *harness) {
	k := h.key(t, "obj")
	e1 := h.mustPut(t, k, "v1")
	e2, err := h.put(t, k, "v2", storage.PutCondition{IfMatch: e1})
	if err != nil {
		t.Fatalf("IfMatch put with the current etag: %v", err)
	}
	if e2 == e1 {
		t.Fatal("new content got the old etag")
	}
	_, err = h.put(t, k, "v3", storage.PutCondition{IfMatch: e1})
	wantCode(t, "IfMatch put with a stale etag", err, obs.PushRefused)
	obj, body := h.mustGet(t, k)
	if body != "v2" || obj.ETag != e2 {
		t.Fatalf("after refusal: body %q etag %s, want v2 %s", body, obj.ETag, e2)
	}
}

func testPutIfMatchMissing(t *testing.T, h *harness) {
	k := h.key(t, "obj")
	e := h.mustPut(t, h.key(t, "other"), "x")
	_, err := h.put(t, k, "v", storage.PutCondition{IfMatch: e})
	wantCode(t, "IfMatch put on a missing key", err, obs.PushRefused)
	_, err = h.s.Head(ctx(t), k)
	wantCode(t, "head after refused put", err, obs.NotFound)
}

func testPutUnconditional(t *testing.T, h *harness) {
	k := h.key(t, "obj")
	h.mustPut(t, k, "a")
	e := h.mustPut(t, k, "b")
	obj, body := h.mustGet(t, k)
	if body != "b" || obj.ETag != e {
		t.Fatalf("got %q %s, want b %s", body, obj.ETag, e)
	}
}

func testPutFromPosition(t *testing.T, h *harness) {
	k := h.key(t, "obj")
	r := strings.NewReader("skip|keep|trailing")
	if _, err := r.Seek(5, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := h.s.Put(ctx(t), k, r, 4, storage.PutCondition{}); err != nil {
		t.Fatalf("put: %v", err)
	}
	obj, body := h.mustGet(t, k)
	if body != "keep" || obj.Size != 4 {
		t.Fatalf("stored %q (size %d), want \"keep\"", body, obj.Size)
	}
}

func testPutBothConditions(t *testing.T, h *harness) {
	_, err := h.put(t, h.key(t, "obj"), "x", storage.PutCondition{IfMatch: `"abc"`, IfAbsent: true})
	wantCode(t, "put with both conditions", err, obs.Internal)
}

func testGet(t *testing.T, h *harness) {
	k := h.key(t, "obj")
	e := h.mustPut(t, k, "hello")
	obj, body := h.mustGet(t, k)
	if body != "hello" || obj.ETag != e || obj.Size != 5 || obj.Key != k {
		t.Fatalf("get: %+v %q", obj, body)
	}
	if obj.Modified.IsZero() {
		t.Fatal("get: zero Modified")
	}

	var buf bytes.Buffer
	obj, nm, err := h.s.Get(ctx(t), k, e, &buf)
	if err != nil || !nm || buf.Len() != 0 {
		t.Fatalf("get with matching ifNoneMatch: notModified %v, %d bytes, err %v", nm, buf.Len(), err)
	}
	if obj.ETag != e {
		t.Fatalf("notModified get: etag %s want %s", obj.ETag, e)
	}

	buf.Reset()
	obj, nm, err = h.s.Get(ctx(t), k, `"0123456789abcdef0123456789abcdef"`, &buf)
	if err != nil || nm || buf.String() != "hello" || obj.ETag != e {
		t.Fatalf("get with other ifNoneMatch: notModified %v, body %q, err %v", nm, buf.String(), err)
	}
}

func testGetNotFound(t *testing.T, h *harness) {
	var buf bytes.Buffer
	_, _, err := h.s.Get(ctx(t), h.key(t, "missing"), "", &buf)
	wantCode(t, "get missing", err, obs.NotFound)
	_, _, err = h.s.Get(ctx(t), h.key(t, "missing"), `"0123456789abcdef0123456789abcdef"`, &buf)
	wantCode(t, "get missing with ifNoneMatch", err, obs.NotFound)
}

func testHead(t *testing.T, h *harness) {
	k := h.key(t, "obj")
	e := h.mustPut(t, k, "abc")
	obj, err := h.s.Head(ctx(t), k)
	if err != nil {
		t.Fatal(err)
	}
	if obj.ETag != e || obj.Size != 3 || obj.Key != k || obj.Modified.IsZero() {
		t.Fatalf("head: %+v, want etag %s size 3", obj, e)
	}
	_, err = h.s.Head(ctx(t), h.key(t, "missing"))
	wantCode(t, "head missing", err, obs.NotFound)
}

func testCopy(t *testing.T, h *harness) {
	src, dst := h.key(t, "src"), h.key(t, "dst")
	h.mustPut(t, src, "payload")
	h.mustPut(t, dst, "old")
	if err := h.s.Copy(ctx(t), src, dst, ""); err != nil {
		t.Fatalf("copy: %v", err)
	}
	if _, body := h.mustGet(t, dst); body != "payload" {
		t.Fatalf("copy: dst holds %q", body)
	}
}

func testCopyIfSrcMatch(t *testing.T, h *harness) {
	src, dst := h.key(t, "src"), h.key(t, "dst")
	e1 := h.mustPut(t, src, "one")
	if err := h.s.Copy(ctx(t), src, dst, e1); err != nil {
		t.Fatalf("copy with current etag: %v", err)
	}
	if _, body := h.mustGet(t, dst); body != "one" {
		t.Fatalf("dst holds %q", body)
	}
	h.mustPut(t, src, "two")
	err := h.s.Copy(ctx(t), src, h.key(t, "dst2"), e1)
	wantCode(t, "copy with stale etag", err, obs.PushRefused)
	_, err = h.s.Head(ctx(t), h.key(t, "dst2"))
	wantCode(t, "head of refused copy's dst", err, obs.NotFound)
}

func testCopyMissing(t *testing.T, h *harness) {
	err := h.s.Copy(ctx(t), h.key(t, "missing"), h.key(t, "dst"), "")
	wantCode(t, "copy from missing source", err, obs.NotFound)
	err = h.s.Copy(ctx(t), h.key(t, "missing"), h.key(t, "dst"), `"0123456789abcdef0123456789abcdef"`)
	wantCode(t, "copy from missing source with ifSrcMatch", err, obs.NotFound)
}

func testList(t *testing.T, h *harness) {
	dir := h.key(t, "dir/")
	// Byte order, not any locale's: '-' < '.' < '/' < '0' < 'A' < '_' < 'a'.
	keys := []string{"b", "a/x", "a-x", "a.x", "a0", "aA", "a_", "aa", "a/y/z"}
	etags := map[string]string{}
	for _, k := range keys {
		etags[dir+k] = h.mustPut(t, dir+k, "content of "+k)
	}
	h.mustPut(t, h.key(t, "dir-outside"), "x")

	got, err := h.s.List(ctx(t), dir)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"a-x", "a.x", "a/x", "a/y/z", "a0", "aA", "a_", "aa", "b"}
	if len(got) != len(want) {
		t.Fatalf("list: %d objects, want %d", len(got), len(want))
	}
	for i, o := range got {
		if o.Key != dir+want[i] {
			t.Fatalf("list[%d] = %s, want %s", i, o.Key, dir+want[i])
		}
		if o.ETag != etags[o.Key] || o.Size != int64(len("content of "+want[i])) {
			t.Fatalf("list[%d]: %+v, want etag %s", i, o, etags[o.Key])
		}
	}

	empty, err := h.s.List(ctx(t), h.key(t, "nothing/"))
	if err != nil || len(empty) != 0 {
		t.Fatalf("list of empty prefix: %d objects, err %v", len(empty), err)
	}
}

func testDelete(t *testing.T, h *harness) {
	k := h.key(t, "obj")
	h.mustPut(t, k, "x")
	if err := h.s.Delete(ctx(t), k); err != nil {
		t.Fatal(err)
	}
	_, err := h.s.Head(ctx(t), k)
	wantCode(t, "head after delete", err, obs.NotFound)
	if err := h.s.Delete(ctx(t), k); err != nil {
		t.Fatalf("delete of a missing key: %v", err)
	}
}

// testSignGet fetches the address when it is http(s), with and without a
// filename to save the download under; other schemes (the in-memory
// store's) are checked for carrying the filename.
func testSignGet(t *testing.T, h *harness) {
	k := h.key(t, "obj")
	h.mustPut(t, k, "signed body")
	for _, name := range []string{"", "acme works.sqlite"} {
		u, err := h.s.SignGet(ctx(t), k, time.Minute, name)
		if err != nil || u == "" {
			t.Fatalf("sign: %q %v", u, err)
		}
		if !strings.HasPrefix(u, "http://") && !strings.HasPrefix(u, "https://") {
			if name != "" && !strings.Contains(u, url.QueryEscape(storage.Disposition(name))) {
				t.Fatalf("signed address %q does not name %q", u, name)
			}
			continue
		}
		got, disp := fetchWithDisposition(t, u)
		if got != "signed body" {
			t.Fatalf("signed get returned %q", got)
		}
		if name != "" && disp != storage.Disposition(name) {
			t.Fatalf("signed get with filename %q: Content-Disposition %q", name, disp)
		}
	}
}

func testLarge(t *testing.T, h *harness) {
	k := h.key(t, "large")
	src := newPattern(h.opts.LargeSize, 7)
	e, err := h.s.Put(ctx(t), k, src, h.opts.LargeSize, storage.PutCondition{IfAbsent: true})
	if err != nil {
		t.Fatalf("put large: %v", err)
	}
	w := newHashWriter()
	obj, _, err := h.s.Get(ctx(t), k, "", w)
	if err != nil {
		t.Fatalf("get large: %v", err)
	}
	if obj.ETag != e || obj.Size != h.opts.LargeSize || w.n != h.opts.LargeSize {
		t.Fatalf("large: meta %+v, %d bytes written, want %d", obj, w.n, h.opts.LargeSize)
	}
	if w.sum() != newPattern(h.opts.LargeSize, 7).sum() {
		t.Fatal("large: content differs")
	}
}

func testConcurrentPuts(t *testing.T, h *harness) {
	k := h.key(t, "contended")
	etag := h.race(t, k, 0, storage.PutCondition{IfAbsent: true})
	for round := 1; round < h.opts.Rounds; round++ {
		etag = h.race(t, k, round, storage.PutCondition{IfMatch: etag})
	}
}
