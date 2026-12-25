// Package fsblobs is a local-filesystem blobs.Store. Each blob lives under
// root/<key> with a small JSON metadata sidecar storing its media type.
// Handler serves signed upload and download URLs over local HTTP.
package fsblobs

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/rafritts/veratheon/internal/blobs"
	"github.com/rafritts/veratheon/internal/obs"
	"github.com/rafritts/veratheon/internal/storage"
)

var _ blobs.Store = (*Store)(nil)

type blobMeta struct {
	Type string `json:"type"`
}

type signedToken struct {
	key      string
	put      bool
	size     int64
	typ      string
	filename string
	expires  time.Time
}

// Store stores doc blobs on local disk. Safe for concurrent use.
type Store struct {
	root    string
	mu      sync.Mutex
	base    string
	now     func() time.Time
	maxSize int64
	signed  map[string]signedToken
}

// New opens or creates a local blob store under root.
func New(root string) (*Store, error) {
	abs, err := filepath.Abs(root)
	if err != nil {
		return nil, obs.E(obs.Internal, "fsblobs: abs root", err)
	}
	if err := os.MkdirAll(abs, 0o700); err != nil {
		return nil, obs.E(obs.StoreUnreachable, "fsblobs: create root", err)
	}
	return &Store{root: abs, now: time.Now, signed: map[string]signedToken{}}, nil
}

// SetBase sets the base HTTP URL used by SignPut and SignGet.
func (s *Store) SetBase(base string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.base = strings.TrimRight(base, "/")
}

// SetMaxSize caps the maximum accepted blob size in bytes (0 = unlimited).
func (s *Store) SetMaxSize(n int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.maxSize = n
}

func (s *Store) pathFor(key string) (string, error) {
	if key == "" || strings.HasPrefix(key, "/") || strings.Contains(key, "\x00") {
		return "", obs.E(obs.Internal, "fsblobs: invalid key", nil)
	}
	clean := filepath.Clean(filepath.FromSlash(key))
	if clean == "." || strings.HasPrefix(clean, "..") || filepath.IsAbs(clean) {
		return "", obs.E(obs.Internal, "fsblobs: invalid key path", nil)
	}
	return filepath.Join(s.root, clean), nil
}

func metaPath(p string) string { return p + ".vth_meta" }

func (s *Store) token() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func (s *Store) pruneSignedLocked(now time.Time) {
	for k, v := range s.signed {
		if now.After(v.expires) {
			delete(s.signed, k)
		}
	}
}

func (s *Store) SignPut(ctx context.Context, key string, size int64, typ string, ttl time.Duration) (blobs.Upload, error) {
	if err := ctx.Err(); err != nil {
		return blobs.Upload{}, obs.E(obs.StoreUnreachable, "fsblobs: context ended", err)
	}
	if _, err := s.pathFor(key); err != nil {
		return blobs.Upload{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	s.pruneSignedLocked(now)
	if s.maxSize > 0 && size > s.maxSize {
		return blobs.Upload{}, obs.E(obs.TooLarge, "fsblobs: over size limit", nil)
	}
	t := s.token()
	exp := now.Add(ttl)
	s.signed[t] = signedToken{key: key, put: true, size: size, typ: typ, expires: exp}
	return blobs.Upload{
		Method:  "PUT",
		URL:     s.base + "/fsblobs/upload/" + t,
		Headers: [][2]string{{"Content-Type", typ}},
		Expires: exp,
	}, nil
}

func (s *Store) SignGet(ctx context.Context, key string, ttl time.Duration, filename string) (string, time.Time, error) {
	if err := ctx.Err(); err != nil {
		return "", time.Time{}, obs.E(obs.StoreUnreachable, "fsblobs: context ended", err)
	}
	if _, err := s.pathFor(key); err != nil {
		return "", time.Time{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	s.pruneSignedLocked(now)
	t := s.token()
	exp := now.Add(ttl)
	s.signed[t] = signedToken{key: key, filename: filename, expires: exp}
	u := s.base + "/fsblobs/object/" + t
	if filename != "" {
		u += "?download=" + url.QueryEscape(filename)
	}
	return u, exp, nil
}

func (s *Store) Put(ctx context.Context, key string, r io.Reader, size int64, typ string) error {
	if err := ctx.Err(); err != nil {
		return obs.E(obs.StoreUnreachable, "fsblobs: context ended", err)
	}
	p, err := s.pathFor(key)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.maxSize > 0 && size > s.maxSize {
		return obs.E(obs.TooLarge, "fsblobs: over size limit", nil)
	}
	if _, err := os.Stat(p); err == nil {
		_, _ = io.Copy(io.Discard, io.LimitReader(r, size))
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return obs.E(obs.StoreUnreachable, "fsblobs: mkdir", err)
	}
	tmp, err := os.CreateTemp(filepath.Dir(p), ".blob-*")
	if err != nil {
		return obs.E(obs.StoreUnreachable, "fsblobs: create temp", err)
	}
	tmpName := tmp.Name()
	n, err := io.Copy(tmp, io.LimitReader(r, size+1))
	if err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return obs.E(obs.StoreUnreachable, "fsblobs: write temp", err)
	}
	if s.maxSize > 0 && n > s.maxSize {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return obs.E(obs.TooLarge, "fsblobs: over size limit", nil)
	}
	if n != size {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return obs.E(obs.Internal, "fsblobs: body does not match declared size", nil)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return obs.E(obs.StoreUnreachable, "fsblobs: sync temp", err)
	}
	_ = tmp.Close()
	if err := os.Rename(tmpName, p); err != nil {
		_ = os.Remove(tmpName)
		return obs.E(obs.StoreUnreachable, "fsblobs: rename", err)
	}
	mb, _ := json.Marshal(blobMeta{Type: typ})
	_ = os.WriteFile(metaPath(p), mb, 0o600)
	return nil
}

func readBlobObject(p, key string) (blobs.Object, error) {
	st, err := os.Stat(p)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return blobs.Object{}, obs.E(obs.NotFound, "fsblobs: not found", err)
		}
		return blobs.Object{}, obs.E(obs.StoreUnreachable, "fsblobs: stat", err)
	}
	var m blobMeta
	if b, err := os.ReadFile(metaPath(p)); err == nil {
		_ = json.Unmarshal(b, &m)
	}
	if m.Type == "" {
		m.Type = "application/octet-stream"
	}
	return blobs.Object{Key: key, Size: st.Size(), Type: m.Type, Modified: st.ModTime().UTC()}, nil
}

func (s *Store) Get(ctx context.Context, key string) (io.ReadCloser, blobs.Object, error) {
	if err := ctx.Err(); err != nil {
		return nil, blobs.Object{}, obs.E(obs.StoreUnreachable, "fsblobs: context ended", err)
	}
	p, err := s.pathFor(key)
	if err != nil {
		return nil, blobs.Object{}, err
	}
	obj, err := readBlobObject(p, key)
	if err != nil {
		return nil, blobs.Object{}, err
	}
	f, err := os.Open(p)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, blobs.Object{}, obs.E(obs.NotFound, "fsblobs: not found", err)
		}
		return nil, blobs.Object{}, obs.E(obs.StoreUnreachable, "fsblobs: open", err)
	}
	return f, obj, nil
}

func (s *Store) Head(ctx context.Context, key string) (blobs.Object, error) {
	if err := ctx.Err(); err != nil {
		return blobs.Object{}, obs.E(obs.StoreUnreachable, "fsblobs: context ended", err)
	}
	p, err := s.pathFor(key)
	if err != nil {
		return blobs.Object{}, err
	}
	return readBlobObject(p, key)
}

func (s *Store) Copy(ctx context.Context, src, dst string) error {
	if err := ctx.Err(); err != nil {
		return obs.E(obs.StoreUnreachable, "fsblobs: context ended", err)
	}
	sp, err := s.pathFor(src)
	if err != nil {
		return err
	}
	dp, err := s.pathFor(dst)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	obj, err := readBlobObject(sp, src)
	if err != nil {
		return err
	}
	if _, err := os.Stat(dp); err == nil {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(dp), 0o700); err != nil {
		return obs.E(obs.StoreUnreachable, "fsblobs: mkdir copy", err)
	}
	in, err := os.Open(sp)
	if err != nil {
		return obs.E(obs.StoreUnreachable, "fsblobs: open src", err)
	}
	defer func() { _ = in.Close() }()
	tmp, err := os.CreateTemp(filepath.Dir(dp), ".bcopy-*")
	if err != nil {
		return obs.E(obs.StoreUnreachable, "fsblobs: create copy temp", err)
	}
	tmpName := tmp.Name()
	if _, err := io.Copy(tmp, in); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return obs.E(obs.StoreUnreachable, "fsblobs: copy bytes", err)
	}
	_ = tmp.Sync()
	_ = tmp.Close()
	if err := os.Rename(tmpName, dp); err != nil {
		_ = os.Remove(tmpName)
		return obs.E(obs.StoreUnreachable, "fsblobs: rename copy", err)
	}
	mb, _ := json.Marshal(blobMeta{Type: obj.Type})
	_ = os.WriteFile(metaPath(dp), mb, 0o600)
	return nil
}

func (s *Store) Delete(ctx context.Context, key string) error {
	if err := ctx.Err(); err != nil {
		return obs.E(obs.StoreUnreachable, "fsblobs: context ended", err)
	}
	p, err := s.pathFor(key)
	if err != nil {
		return err
	}
	if err := os.Remove(p); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return obs.E(obs.StoreUnreachable, "fsblobs: remove", err)
	}
	_ = os.Remove(metaPath(p))
	return nil
}

func (s *Store) List(ctx context.Context, prefix string) ([]blobs.Object, error) {
	if err := ctx.Err(); err != nil {
		return nil, obs.E(obs.StoreUnreachable, "fsblobs: context ended", err)
	}
	trimmed := strings.TrimSuffix(prefix, "/")
	dir := s.root
	if trimmed != "" {
		p, err := s.pathFor(trimmed)
		if err != nil {
			return nil, err
		}
		dir = p
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, obs.E(obs.StoreUnreachable, "fsblobs: readdir", err)
	}
	var out []blobs.Object
	for _, e := range entries {
		if e.IsDir() || strings.HasSuffix(e.Name(), ".vth_meta") || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		key := prefix + e.Name()
		obj, err := readBlobObject(filepath.Join(dir, e.Name()), key)
		if err != nil {
			return nil, err
		}
		out = append(out, obj)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Key < out[j].Key })
	return out, nil
}

// Handler serves signed upload and download URLs created by SignPut/SignGet.
func (s *Store) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
		w.Header().Set("Cache-Control", "no-store")
		switch {
		case r.Method == http.MethodPut && strings.HasPrefix(r.URL.Path, "/fsblobs/upload/"):
			tok := strings.TrimPrefix(r.URL.Path, "/fsblobs/upload/")
			s.mu.Lock()
			now := s.now()
			s.pruneSignedLocked(now)
			st, ok := s.signed[tok]
			maxSz := s.maxSize
			if ok && st.put && !now.After(st.expires) {
				delete(s.signed, tok)
			}
			s.mu.Unlock()
			if !ok || !st.put || now.After(st.expires) {
				http.Error(w, "forbidden", http.StatusForbidden)
				return
			}
			limit := maxSz
			if st.size > 0 && (limit <= 0 || st.size < limit) {
				limit = st.size
			}
			if limit <= 0 {
				limit = 512 << 20
			}
			body := http.MaxBytesReader(w, r.Body, limit)
			size := st.size
			if size <= 0 {
				size = limit
			}
			typ := st.typ
			if typ == "" {
				typ = "application/octet-stream"
			}
			if err := s.Put(r.Context(), st.key, body, size, typ); err != nil {
				var maxErr *http.MaxBytesError
				if obs.CodeOf(err) == obs.TooLarge || errors.As(err, &maxErr) {
					http.Error(w, "too large", http.StatusRequestEntityTooLarge)
					return
				}
				http.Error(w, "error", http.StatusInternalServerError)
				return
			}
			w.WriteHeader(http.StatusOK)
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/fsblobs/object/"):
			tok := strings.TrimPrefix(r.URL.Path, "/fsblobs/object/")
			s.mu.Lock()
			now := s.now()
			s.pruneSignedLocked(now)
			st, ok := s.signed[tok]
			s.mu.Unlock()
			if !ok || st.put || now.After(st.expires) {
				http.Error(w, "not found", http.StatusNotFound)
				return
			}
			rc, obj, err := s.Get(r.Context(), st.key)
			if err != nil {
				http.Error(w, "not found", http.StatusNotFound)
				return
			}
			defer func() { _ = rc.Close() }()
			w.Header().Set("Content-Type", obj.Type)
			name := st.filename
			if name == "" {
				name = "download"
			}
			w.Header().Set("Content-Disposition", storage.Disposition(name))
			_, _ = io.Copy(w, rc)
		default:
			http.Error(w, "not found", http.StatusNotFound)
		}
	})
}
