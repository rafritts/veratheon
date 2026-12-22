// Package memstore is an in-memory storage.ObjectStore for tests, with
// injectable faults (see faults.go). It is safe for concurrent use.
//
// ETags follow S3 for single-part uploads: the quoted MD5 of the content. So,
// as in S3, writing identical bytes gives an identical ETag, and a copy keeps
// its source's ETag.
package memstore

import (
	"bytes"
	"context"
	"crypto/md5"
	"encoding/hex"
	"io"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/storage"
)

var _ storage.ObjectStore = (*Store)(nil)

type object struct {
	data     []byte
	etag     string
	modified time.Time
}

func (o object) meta(key string) storage.Object {
	return storage.Object{Key: key, ETag: o.etag, Size: int64(len(o.data)), Modified: o.modified}
}

// Store is the in-memory object store. The zero value is not usable; call New.
type Store struct {
	mu      sync.Mutex
	objects map[string]object
	faults  map[Op][]fault
	delay   map[Op]time.Duration
	count   map[Op]int
	hook    func(Call)
}

// New returns an empty store with no faults.
func New() *Store {
	return &Store{
		objects: map[string]object{},
		faults:  map[Op][]fault{},
		delay:   map[Op]time.Duration{},
		count:   map[Op]int{},
	}
}

func etagOf(data []byte) string {
	sum := md5.Sum(data)
	return `"` + hex.EncodeToString(sum[:]) + `"`
}

func (s *Store) Get(ctx context.Context, key, ifNoneMatch string, w io.Writer) (obj storage.Object, notModified bool, err error) {
	c := Call{Op: OpGet, Key: key}
	lost, err := s.begin(ctx, c)
	if err != nil {
		return storage.Object{}, false, s.end(c, false, err)
	}
	s.mu.Lock()
	o, ok := s.objects[key]
	s.mu.Unlock()
	switch {
	case !ok:
		err = obs.E(obs.NotFound, "memstore: get missing key", nil)
	case ifNoneMatch != "" && ifNoneMatch == o.etag:
		obj, notModified = o.meta(key), true
	default:
		obj = o.meta(key)
		// The stored slice is never mutated (Put replaces it), so writing
		// it outside the lock is safe.
		if _, werr := w.Write(o.data); werr != nil {
			err = obs.E(obs.Internal, "memstore: write object to caller", werr)
		}
	}
	if err != nil {
		return storage.Object{}, false, s.end(c, lost, err)
	}
	return obj, notModified, s.end(c, lost, nil)
}

func (s *Store) Put(ctx context.Context, key string, r io.ReadSeeker, size int64, cond storage.PutCondition) (string, error) {
	c := Call{Op: OpPut, Key: key}
	if cond.IfMatch != "" && cond.IfAbsent {
		return "", obs.E(obs.Internal, "memstore: put with both IfMatch and IfAbsent", nil)
	}
	lost, err := s.begin(ctx, c)
	if err != nil {
		return "", s.end(c, false, err)
	}
	var buf bytes.Buffer
	n, rerr := io.CopyN(&buf, r, size)
	if rerr != nil || n != size {
		return "", s.end(c, false, obs.E(obs.Internal, "memstore: read upload body", rerr))
	}
	data := buf.Bytes()
	etag := etagOf(data)

	s.mu.Lock()
	cur, exists := s.objects[key]
	refused := (cond.IfAbsent && exists) || (cond.IfMatch != "" && (!exists || cur.etag != cond.IfMatch))
	if !refused {
		s.objects[key] = object{data: data, etag: etag, modified: time.Now().UTC()}
	}
	s.mu.Unlock()
	if refused {
		return "", s.end(c, false, obs.E(obs.PushRefused, "memstore: put condition not met", nil))
	}
	if err := s.end(c, lost, nil); err != nil {
		return "", err
	}
	return etag, nil
}

func (s *Store) Head(ctx context.Context, key string) (storage.Object, error) {
	c := Call{Op: OpHead, Key: key}
	lost, err := s.begin(ctx, c)
	if err != nil {
		return storage.Object{}, s.end(c, false, err)
	}
	s.mu.Lock()
	o, ok := s.objects[key]
	s.mu.Unlock()
	if !ok {
		return storage.Object{}, s.end(c, false, obs.E(obs.NotFound, "memstore: head missing key", nil))
	}
	if err := s.end(c, lost, nil); err != nil {
		return storage.Object{}, err
	}
	return o.meta(key), nil
}

func (s *Store) Copy(ctx context.Context, src, dst, ifSrcMatch string) error {
	c := Call{Op: OpCopy, Key: dst, Src: src}
	lost, err := s.begin(ctx, c)
	if err != nil {
		return s.end(c, false, err)
	}
	s.mu.Lock()
	o, ok := s.objects[src]
	switch {
	case !ok:
		err = obs.E(obs.NotFound, "memstore: copy missing source", nil)
	case ifSrcMatch != "" && o.etag != ifSrcMatch:
		err = obs.E(obs.PushRefused, "memstore: copy source changed", nil)
	default:
		o.modified = time.Now().UTC()
		s.objects[dst] = o
	}
	s.mu.Unlock()
	if err != nil {
		return s.end(c, false, err)
	}
	return s.end(c, lost, nil)
}

func (s *Store) List(ctx context.Context, prefix string) ([]storage.Object, error) {
	c := Call{Op: OpList, Key: prefix}
	lost, err := s.begin(ctx, c)
	if err != nil {
		return nil, s.end(c, false, err)
	}
	s.mu.Lock()
	var out []storage.Object
	for k, o := range s.objects {
		if strings.HasPrefix(k, prefix) {
			out = append(out, o.meta(k))
		}
	}
	s.mu.Unlock()
	sort.Slice(out, func(i, j int) bool { return out[i].Key < out[j].Key })
	if err := s.end(c, lost, nil); err != nil {
		return nil, err
	}
	return out, nil
}

func (s *Store) Delete(ctx context.Context, key string) error {
	c := Call{Op: OpDelete, Key: key}
	lost, err := s.begin(ctx, c)
	if err != nil {
		return s.end(c, false, err)
	}
	s.mu.Lock()
	delete(s.objects, key)
	s.mu.Unlock()
	return s.end(c, lost, nil)
}

// SignGet returns a mem:// address. Nothing serves it; it exists so code
// that hands out download addresses can be tested. The filename rides in
// the address as response-content-disposition, as S3's does.
func (s *Store) SignGet(ctx context.Context, key string, ttl time.Duration, filename string) (string, error) {
	c := Call{Op: OpSignGet, Key: key}
	lost, err := s.begin(ctx, c)
	if err != nil {
		return "", s.end(c, false, err)
	}
	if err := s.end(c, lost, nil); err != nil {
		return "", err
	}
	u := url.URL{Scheme: "mem", Host: "memstore", Path: "/" + key}
	q := url.Values{"expires": {time.Now().Add(ttl).UTC().Format(time.RFC3339)}}
	if filename != "" {
		q.Set("response-content-disposition", storage.Disposition(filename))
	}
	u.RawQuery = q.Encode()
	return u.String(), nil
}
