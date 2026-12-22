package host

import (
	"crypto/rand"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

const (
	fileName   = "workspace.sqlite"
	etagName   = "etag"
	pullPrefix = ".pull-"
	workPrefix = ".work-"
	etagPrefix = ".etag-"
)

// Entry is one workspace's place in the cache. Its fields are guarded by the
// cache's mutex. File changes happen only while the entry is pinned, which is
// what keeps them apart from eviction.
type Entry struct {
	c   *Cache
	id  string
	dir string

	pins     int
	lastUsed time.Time
	cached   bool // workspace.sqlite and etag on disk agree with etag below
	etag     string
	size     int64
	gen      uint64 // bumped by every change to the local copy
	flight   *flight
	pulls    int // pull goroutines still running, joined or abandoned
}

// Unpin releases one Pin. Releasing the last one may be what lets the
// cache back under its budget: a file in use could not be removed while
// something else was being added, so the removal happens now rather than at
// the next download or sweep.
func (e *Entry) Unpin() {
	c := e.c
	c.mu.Lock()
	if e.pins > 0 {
		e.pins--
	}
	e.lastUsed = c.cfg.Now()
	var victims []victim
	if e.pins == 0 {
		victims = c.evictLocked(c.cfg.Now(), false)
	}
	c.mu.Unlock()
	c.remove(victims)
}

// WorkPath is a fresh path in the entry's directory where a checkout may
// build the next version of the file, so Install can be a rename. A work
// file that is never installed should be removed by the caller; New removes
// any a crash left.
func (e *Entry) WorkPath() string {
	// An error here resurfaces as soon as the caller creates the file.
	_ = os.MkdirAll(e.dir, 0o755)
	return filepath.Join(e.dir, workPrefix+randHex())
}

// Install replaces workspace.sqlite with the file at path and records etag.
// It is called after the store accepted an upload of exactly that file.
func (e *Entry) Install(path, etag string) error {
	if filepath.Dir(path) != e.dir || !strings.HasPrefix(filepath.Base(path), ".") {
		return obs.E(obs.Internal, "install a file from outside the entry's scratch", nil)
	}
	if etag == "" {
		return obs.E(obs.Internal, "install without an etag", nil)
	}
	fi, err := os.Stat(path)
	if err != nil {
		return obs.E(obs.Internal, "stat file to install", err)
	}
	c := e.c
	c.mu.Lock()
	if e.pins == 0 {
		c.mu.Unlock()
		return obs.E(obs.Internal, "install on an unpinned cache entry", nil)
	}
	err = e.installLocked(path, etag, fi.Size())
	e.lastUsed = c.cfg.Now()
	victims := c.evictLocked(c.cfg.Now(), false)
	c.mu.Unlock()
	c.remove(victims)
	return err
}

// installLocked renames src over workspace.sqlite. The etag file goes first
// and comes back last, so a crash between the steps leaves a directory that
// is not cached rather than a file paired with the wrong etag. The cache is
// disposable, so nothing is synced to disk.
func (e *Entry) installLocked(src, etag string, size int64) error {
	e.gen++
	e.cached = false
	if err := removeIfPresent(e.etagPath()); err != nil {
		return obs.E(obs.Internal, "remove old etag file", err)
	}
	if err := os.Rename(src, e.filePath()); err != nil {
		return obs.E(obs.Internal, "rename new workspace file into place", err)
	}
	tmp := filepath.Join(e.dir, etagPrefix+randHex())
	if err := os.WriteFile(tmp, []byte(etag), 0o644); err != nil {
		_ = os.Remove(tmp)
		return obs.E(obs.Internal, "write etag file", err)
	}
	if err := os.Rename(tmp, e.etagPath()); err != nil {
		_ = os.Remove(tmp)
		return obs.E(obs.Internal, "rename etag file into place", err)
	}
	e.cached, e.etag, e.size = true, etag, size
	return nil
}

// dropLocked removes the local copy, etag first for the same reason as in
// installLocked.
func (e *Entry) dropLocked() error {
	e.gen++
	e.cached, e.etag, e.size = false, "", 0
	if err := removeIfPresent(e.etagPath()); err != nil {
		return obs.E(obs.Internal, "remove etag file", err)
	}
	if err := removeIfPresent(e.filePath()); err != nil {
		return obs.E(obs.Internal, "remove workspace file", err)
	}
	return nil
}

// adopt reads what a previous process left in the entry's directory. Scratch
// is removed; a copy without a readable etag is removed too, since nothing
// says which version it is.
func (e *Entry) adopt() error {
	des, err := os.ReadDir(e.dir)
	if err != nil {
		return obs.E(obs.Internal, "list workspace cache directory", err)
	}
	for _, de := range des {
		if strings.HasPrefix(de.Name(), ".") {
			if err := os.RemoveAll(filepath.Join(e.dir, de.Name())); err != nil {
				return obs.E(obs.Internal, "remove leftover scratch file", err)
			}
		}
	}
	etag, err := os.ReadFile(e.etagPath())
	fi, ferr := os.Stat(e.filePath())
	if err != nil || len(etag) == 0 || ferr != nil || !fi.Mode().IsRegular() {
		return e.dropLocked()
	}
	e.cached, e.etag, e.size = true, string(etag), fi.Size()
	return nil
}

func (e *Entry) stateLocked() State {
	if !e.cached {
		return State{}
	}
	return State{Path: e.filePath(), ETag: e.etag, Exists: true, Size: e.size}
}

func (e *Entry) filePath() string { return filepath.Join(e.dir, fileName) }
func (e *Entry) etagPath() string { return filepath.Join(e.dir, etagName) }

func randHex() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
