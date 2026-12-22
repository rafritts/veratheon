// Package memblobs is blob storage in memory, for tests. It keeps the
// contract of blobs.Store, injects faults on demand, and serves the
// addresses it signs over HTTP (Handler), so a test can upload with a plain
// PUT the way a bot does.
package memblobs

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"io"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/blobs"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

type blob struct {
	data     []byte
	typ      string
	modified time.Time
}

type grant struct {
	key      string
	put      bool
	typ      string
	filename string
	expires  time.Time
}

// Store is safe for concurrent use.
type Store struct {
	mu      sync.Mutex
	blobs   map[string]blob
	signed  map[string]grant // token → what it lets its holder do
	base    string
	now     func() time.Time
	faults  map[Op][]obs.Code
	count   map[Op]int
	maxSize int64
}

// New makes an empty store. Addresses are signed under base (the address
// of a server running Handler); "" signs them under memblobs://.
func New() *Store {
	return &Store{blobs: map[string]blob{}, signed: map[string]grant{}, base: "memblobs://", now: time.Now,
		faults: map[Op][]obs.Code{}, count: map[Op]int{}}
}

// SetBase sets the address signed addresses start with.
func (s *Store) SetBase(base string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.base = strings.TrimRight(base, "/")
}

// SetClock replaces time.Now, for blob ages and address lapses.
func (s *Store) SetClock(now func() time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.now = now
}

// SetMaxSize makes Put and uploads refuse more than n bytes, as a bucket's
// size limit does. Zero is no limit.
func (s *Store) SetMaxSize(n int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.maxSize = n
}

// Age sets when key was stored, to test the orphan sweep.
func (s *Store) Age(key string, at time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if b, ok := s.blobs[key]; ok {
		b.modified = at
		s.blobs[key] = b
	}
}

// Keys returns every stored key, sorted.
func (s *Store) Keys() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]string, 0, len(s.blobs))
	for k := range s.blobs {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func (s *Store) token() string {
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func (s *Store) SignPut(ctx context.Context, key string, size int64, typ string, ttl time.Duration) (blobs.Upload, error) {
	if err := s.begin(OpSignPut); err != nil {
		return blobs.Upload{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	t := s.token()
	exp := s.now().Add(ttl)
	s.signed[t] = grant{key: key, put: true, typ: typ, expires: exp}
	return blobs.Upload{Method: "PUT", URL: s.base + "/upload/" + key + "?token=" + t,
		Headers: [][2]string{{"Content-Type", typ}}, Expires: exp}, nil
}

func (s *Store) SignGet(ctx context.Context, key string, ttl time.Duration, filename string) (string, time.Time, error) {
	if err := s.begin(OpSignGet); err != nil {
		return "", time.Time{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	t := s.token()
	exp := s.now().Add(ttl)
	s.signed[t] = grant{key: key, filename: filename, expires: exp}
	u := s.base + "/object/" + key + "?token=" + t
	if filename != "" {
		u += "&download=" + url.QueryEscape(filename)
	}
	return u, exp, nil
}

func (s *Store) Put(ctx context.Context, key string, r io.Reader, size int64, typ string) error {
	if err := s.begin(OpPut); err != nil {
		return err
	}
	data, err := io.ReadAll(io.LimitReader(r, size+1))
	if err != nil {
		return obs.E(obs.StoreUnreachable, "memblobs: read put body", err)
	}
	return s.store(key, data, size, typ)
}

func (s *Store) store(key string, data []byte, size int64, typ string) error {
	if int64(len(data)) != size {
		return obs.E(obs.Internal, "memblobs: put body is not the declared size", nil)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.maxSize > 0 && size > s.maxSize {
		return obs.E(obs.TooLarge, "memblobs: over the size limit", nil)
	}
	if _, ok := s.blobs[key]; !ok {
		s.blobs[key] = blob{data: data, typ: typ, modified: s.now()}
	}
	return nil
}

func (s *Store) Get(ctx context.Context, key string) (io.ReadCloser, blobs.Object, error) {
	if err := s.begin(OpGet); err != nil {
		return nil, blobs.Object{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	b, ok := s.blobs[key]
	if !ok {
		return nil, blobs.Object{}, obs.E(obs.NotFound, "memblobs: no such key", nil)
	}
	return io.NopCloser(bytes.NewReader(b.data)), object(key, b), nil
}

func (s *Store) Head(ctx context.Context, key string) (blobs.Object, error) {
	if err := s.begin(OpHead); err != nil {
		return blobs.Object{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	b, ok := s.blobs[key]
	if !ok {
		return blobs.Object{}, obs.E(obs.NotFound, "memblobs: no such key", nil)
	}
	return object(key, b), nil
}

func (s *Store) Copy(ctx context.Context, src, dst string) error {
	if err := s.begin(OpCopy); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	b, ok := s.blobs[src]
	if !ok {
		return obs.E(obs.NotFound, "memblobs: no such copy source", nil)
	}
	if _, ok := s.blobs[dst]; !ok {
		b.modified = s.now()
		s.blobs[dst] = b
	}
	return nil
}

func (s *Store) Delete(ctx context.Context, key string) error {
	if err := s.begin(OpDelete); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.blobs, key)
	return nil
}

func (s *Store) List(ctx context.Context, prefix string) ([]blobs.Object, error) {
	if err := s.begin(OpList); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []blobs.Object
	for k, b := range s.blobs {
		if rest, ok := strings.CutPrefix(k, prefix); ok && !strings.Contains(rest, "/") {
			out = append(out, object(k, b))
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Key < out[j].Key })
	return out, nil
}

func object(key string, b blob) blobs.Object {
	return blobs.Object{Key: key, Size: int64(len(b.data)), Type: b.typ, Modified: b.modified}
}
