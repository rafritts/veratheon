// Package fsstore is a local-filesystem storage.ObjectStore. Each key is
// stored under root/objects/<sha256(key)> with a companion JSON metadata file
// holding the exact key and content ETag. Keying by hash avoids macOS
// case-insensitive filesystem collisions and file-vs-directory key conflicts,
// while atomic temp+fsync+rename under an in-process mutex and OS flock
// upholds strict IfMatch / IfAbsent conditional safety.
package fsstore

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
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
	"syscall"
	"time"

	"github.com/rafritts/veratheon/internal/obs"
	"github.com/rafritts/veratheon/internal/storage"
)

var _ storage.ObjectStore = (*Store)(nil)

type objMeta struct {
	Key  string `json:"key"`
	ETag string `json:"etag"`
}

type signedGet struct {
	key      string
	filename string
	expires  time.Time
}

// Store stores workspace objects on local disk. Safe for concurrent use
// within a process and across processes sharing the same root directory.
type Store struct {
	root   string
	mu     sync.Mutex
	base   string
	now    func() time.Time
	signed map[string]signedGet
}

// New opens or creates a local object store under root.
func New(root string) (*Store, error) {
	abs, err := filepath.Abs(root)
	if err != nil {
		return nil, obs.E(obs.Internal, "fsstore: abs root", err)
	}
	if err := os.MkdirAll(filepath.Join(abs, "objects"), 0o700); err != nil {
		return nil, obs.E(obs.StoreUnreachable, "fsstore: create root", err)
	}
	return &Store{root: abs, now: time.Now, signed: map[string]signedGet{}}, nil
}

// SetBase sets the base HTTP URL used by SignGet (served by Handler).
func (s *Store) SetBase(base string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.base = strings.TrimRight(base, "/")
}

// SetClock replaces time.Now for tests.
func (s *Store) SetClock(now func() time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if now == nil {
		now = time.Now
	}
	s.now = now
}

func (s *Store) lockFile() (*os.File, error) {
	f, err := os.OpenFile(filepath.Join(s.root, ".store.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, obs.E(obs.StoreUnreachable, "fsstore: open lock", err)
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		_ = f.Close()
		return nil, obs.E(obs.StoreUnreachable, "fsstore: flock", err)
	}
	return f, nil
}

func unlockFile(f *os.File) {
	if f == nil {
		return
	}
	_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
	_ = f.Close()
}

func (s *Store) objPaths(key string) (dataPath, metaPath string, err error) {
	if key == "" || strings.Contains(key, "\x00") {
		return "", "", obs.E(obs.Internal, "fsstore: invalid key", nil)
	}
	sum := sha256.Sum256([]byte(key))
	id := hex.EncodeToString(sum[:])
	base := filepath.Join(s.root, "objects", id)
	return base + ".bin", base + ".meta.json", nil
}

func readMeta(dataPath, metaPath string) (storage.Object, error) {
	st, err := os.Stat(dataPath)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return storage.Object{}, obs.E(obs.NotFound, "fsstore: key not found", err)
		}
		return storage.Object{}, obs.E(obs.StoreUnreachable, "fsstore: stat object", err)
	}
	raw, err := os.ReadFile(metaPath)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return storage.Object{}, obs.E(obs.NotFound, "fsstore: meta not found", err)
		}
		return storage.Object{}, obs.E(obs.StoreUnreachable, "fsstore: read meta", err)
	}
	var m objMeta
	if err := json.Unmarshal(raw, &m); err != nil {
		return storage.Object{}, obs.E(obs.Internal, "fsstore: decode meta", err)
	}
	return storage.Object{Key: m.Key, ETag: m.ETag, Size: st.Size(), Modified: st.ModTime().UTC()}, nil
}

func writeMeta(metaPath string, m objMeta) error {
	b, err := json.Marshal(m)
	if err != nil {
		return obs.E(obs.Internal, "fsstore: encode meta", err)
	}
	tmp, err := os.CreateTemp(filepath.Dir(metaPath), ".meta-*")
	if err != nil {
		return obs.E(obs.StoreUnreachable, "fsstore: create meta temp", err)
	}
	name := tmp.Name()
	if _, err := tmp.Write(b); err != nil {
		_ = tmp.Close()
		_ = os.Remove(name)
		return obs.E(obs.StoreUnreachable, "fsstore: write meta", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		_ = os.Remove(name)
		return obs.E(obs.StoreUnreachable, "fsstore: sync meta", err)
	}
	_ = tmp.Close()
	if err := os.Rename(name, metaPath); err != nil {
		_ = os.Remove(name)
		return obs.E(obs.StoreUnreachable, "fsstore: rename meta", err)
	}
	return nil
}

func (s *Store) Get(ctx context.Context, key, ifNoneMatch string, w io.Writer) (storage.Object, bool, error) {
	if err := ctx.Err(); err != nil {
		return storage.Object{}, false, obs.E(obs.StoreUnreachable, "fsstore: context ended", err)
	}
	dp, mp, err := s.objPaths(key)
	if err != nil {
		return storage.Object{}, false, err
	}
	s.mu.Lock()
	lf, err := s.lockFile()
	if err != nil {
		s.mu.Unlock()
		return storage.Object{}, false, err
	}
	defer func() { unlockFile(lf); s.mu.Unlock() }()

	meta, err := readMeta(dp, mp)
	if err != nil {
		return storage.Object{}, false, err
	}
	if ifNoneMatch != "" && meta.ETag == ifNoneMatch {
		return storage.Object{Key: key, ETag: meta.ETag, Modified: meta.Modified}, true, nil
	}
	f, err := os.Open(dp)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return storage.Object{}, false, obs.E(obs.NotFound, "fsstore: key not found", err)
		}
		return storage.Object{}, false, obs.E(obs.StoreUnreachable, "fsstore: open object", err)
	}
	defer func() { _ = f.Close() }()
	if _, err := io.Copy(w, f); err != nil {
		return storage.Object{}, false, obs.E(obs.StoreUnreachable, "fsstore: stream object", err)
	}
	return meta, false, nil
}

func (s *Store) Put(ctx context.Context, key string, r io.ReadSeeker, size int64, cond storage.PutCondition) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", obs.E(obs.StoreUnreachable, "fsstore: context ended", err)
	}
	if cond.IfMatch != "" && cond.IfAbsent {
		return "", obs.E(obs.Internal, "fsstore: both IfMatch and IfAbsent set", nil)
	}
	dp, mp, err := s.objPaths(key)
	if err != nil {
		return "", err
	}
	tmp, err := os.CreateTemp(filepath.Dir(dp), ".put-*")
	if err != nil {
		return "", obs.E(obs.StoreUnreachable, "fsstore: create temp", err)
	}
	tmpName := tmp.Name()
	cleanupTmp := true
	defer func() {
		_ = tmp.Close()
		if cleanupTmp {
			_ = os.Remove(tmpName)
		}
	}()
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(tmp, h), io.LimitReader(r, size))
	if err != nil {
		return "", obs.E(obs.StoreUnreachable, "fsstore: write temp", err)
	}
	if n != size {
		return "", obs.E(obs.Internal, "fsstore: short read for declared size", nil)
	}
	if err := tmp.Sync(); err != nil {
		return "", obs.E(obs.StoreUnreachable, "fsstore: sync temp", err)
	}
	if err := tmp.Close(); err != nil {
		return "", obs.E(obs.StoreUnreachable, "fsstore: close temp", err)
	}
	etag := hex.EncodeToString(h.Sum(nil))

	s.mu.Lock()
	lf, err := s.lockFile()
	if err != nil {
		s.mu.Unlock()
		return "", err
	}
	defer func() { unlockFile(lf); s.mu.Unlock() }()

	existing, headErr := readMeta(dp, mp)
	exists := headErr == nil
	if headErr != nil && obs.CodeOf(headErr) != obs.NotFound {
		return "", headErr
	}
	if cond.IfAbsent && exists {
		return "", obs.E(obs.PushRefused, "fsstore: key already exists", nil)
	}
	if cond.IfMatch != "" && (!exists || existing.ETag != cond.IfMatch) {
		return "", obs.E(obs.PushRefused, "fsstore: etag mismatch", nil)
	}
	if err := os.Rename(tmpName, dp); err != nil {
		return "", obs.E(obs.StoreUnreachable, "fsstore: rename object", err)
	}
	cleanupTmp = false
	if err := writeMeta(mp, objMeta{Key: key, ETag: etag}); err != nil {
		return "", err
	}
	return etag, nil
}

func (s *Store) Head(ctx context.Context, key string) (storage.Object, error) {
	if err := ctx.Err(); err != nil {
		return storage.Object{}, obs.E(obs.StoreUnreachable, "fsstore: context ended", err)
	}
	dp, mp, err := s.objPaths(key)
	if err != nil {
		return storage.Object{}, err
	}
	s.mu.Lock()
	lf, err := s.lockFile()
	if err != nil {
		s.mu.Unlock()
		return storage.Object{}, err
	}
	defer func() { unlockFile(lf); s.mu.Unlock() }()
	return readMeta(dp, mp)
}

func (s *Store) Copy(ctx context.Context, src, dst, ifSrcMatch string) error {
	if err := ctx.Err(); err != nil {
		return obs.E(obs.StoreUnreachable, "fsstore: context ended", err)
	}
	sdp, smp, err := s.objPaths(src)
	if err != nil {
		return err
	}
	ddp, dmp, err := s.objPaths(dst)
	if err != nil {
		return err
	}
	s.mu.Lock()
	lf, err := s.lockFile()
	if err != nil {
		s.mu.Unlock()
		return err
	}
	defer func() { unlockFile(lf); s.mu.Unlock() }()

	meta, err := readMeta(sdp, smp)
	if err != nil {
		return err
	}
	if ifSrcMatch != "" && meta.ETag != ifSrcMatch {
		return obs.E(obs.PushRefused, "fsstore: copy source etag mismatch", nil)
	}
	in, err := os.Open(sdp)
	if err != nil {
		return obs.E(obs.StoreUnreachable, "fsstore: open copy src", err)
	}
	defer func() { _ = in.Close() }()
	tmp, err := os.CreateTemp(filepath.Dir(ddp), ".copy-*")
	if err != nil {
		return obs.E(obs.StoreUnreachable, "fsstore: create copy temp", err)
	}
	tmpName := tmp.Name()
	if _, err := io.Copy(tmp, in); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return obs.E(obs.StoreUnreachable, "fsstore: copy bytes", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return obs.E(obs.StoreUnreachable, "fsstore: sync copy", err)
	}
	_ = tmp.Close()
	if err := os.Rename(tmpName, ddp); err != nil {
		_ = os.Remove(tmpName)
		return obs.E(obs.StoreUnreachable, "fsstore: rename copy", err)
	}
	return writeMeta(dmp, objMeta{Key: dst, ETag: meta.ETag})
}

func (s *Store) List(ctx context.Context, prefix string) ([]storage.Object, error) {
	if err := ctx.Err(); err != nil {
		return nil, obs.E(obs.StoreUnreachable, "fsstore: context ended", err)
	}
	s.mu.Lock()
	lf, err := s.lockFile()
	if err != nil {
		s.mu.Unlock()
		return nil, err
	}
	defer func() { unlockFile(lf); s.mu.Unlock() }()

	objDir := filepath.Join(s.root, "objects")
	entries, err := os.ReadDir(objDir)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, obs.E(obs.StoreUnreachable, "fsstore: readdir", err)
	}
	var out []storage.Object
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".meta.json") {
			continue
		}
		id := strings.TrimSuffix(e.Name(), ".meta.json")
		meta, err := readMeta(filepath.Join(objDir, id+".bin"), filepath.Join(objDir, e.Name()))
		if err != nil {
			if obs.CodeOf(err) == obs.NotFound {
				continue
			}
			return nil, err
		}
		if strings.HasPrefix(meta.Key, prefix) {
			out = append(out, meta)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Key < out[j].Key })
	return out, nil
}

func (s *Store) Delete(ctx context.Context, key string) error {
	if err := ctx.Err(); err != nil {
		return obs.E(obs.StoreUnreachable, "fsstore: context ended", err)
	}
	dp, mp, err := s.objPaths(key)
	if err != nil {
		return err
	}
	s.mu.Lock()
	lf, err := s.lockFile()
	if err != nil {
		s.mu.Unlock()
		return err
	}
	defer func() { unlockFile(lf); s.mu.Unlock() }()

	if err := os.Remove(dp); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return obs.E(obs.StoreUnreachable, "fsstore: remove object", err)
	}
	_ = os.Remove(mp)
	return nil
}

func (s *Store) pruneSignedLocked(now time.Time) {
	for k, v := range s.signed {
		if now.After(v.expires) {
			delete(s.signed, k)
		}
	}
}

func (s *Store) SignGet(ctx context.Context, key string, ttl time.Duration, filename string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", obs.E(obs.StoreUnreachable, "fsstore: context ended", err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	s.pruneSignedLocked(now)
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	tok := hex.EncodeToString(b)
	s.signed[tok] = signedGet{key: key, filename: filename, expires: now.Add(ttl)}
	u := s.base + "/fsstore/" + tok
	if filename != "" {
		u += "?filename=" + url.QueryEscape(filename)
	}
	return u, nil
}

type trackWriter struct {
	w     io.Writer
	wrote bool
}

func (t *trackWriter) Write(p []byte) (int, error) {
	if len(p) > 0 {
		t.wrote = true
	}
	return t.w.Write(p)
}

// Handler serves URLs created by SignGet.
func (s *Store) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
		w.Header().Set("Cache-Control", "no-store")
		tok := strings.TrimPrefix(r.URL.Path, "/fsstore/")
		s.mu.Lock()
		now := s.now()
		s.pruneSignedLocked(now)
		sg, ok := s.signed[tok]
		s.mu.Unlock()
		if !ok || now.After(sg.expires) {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		name := sg.filename
		if name == "" {
			name = "download"
		}
		w.Header().Set("Content-Disposition", storage.Disposition(name))
		w.Header().Set("Content-Type", "application/octet-stream")
		tw := &trackWriter{w: w}
		if _, _, err := s.Get(r.Context(), sg.key, "", tw); err != nil && !tw.wrote {
			http.Error(w, "not found", http.StatusNotFound)
		}
	})
}
