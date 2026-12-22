// Package host keeps this machine's disposable copies of workspace files.
// See VERATHEON_APP.md section 7, "Local layout", and section 8.
//
// On disk: <Dir>/<workspace id>/workspace.sqlite and, beside it, etag.
// workspace.sqlite is only ever a file the store accepted at the etag
// recorded beside it; a directory without a readable etag is not cached.
// Names beginning with "." are this package's scratch (pulls in progress,
// checkout work files, evicted directories awaiting removal) and are removed
// by New, since only a crashed process leaves them behind.
package host

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/storage"
)

// Config sets up a Cache. Zero values take the defaults noted.
type Config struct {
	Dir       string        // required, e.g. /cache
	Budget    int64         // bytes; default 4 GB
	IdleAfter time.Duration // default 30 min
	MaxPulls  int           // concurrent downloads per machine; default 8
	// Verify checks a downloaded file before it is installed. Required. It
	// is injected so this package does not depend on SQLite.
	Verify func(path string) error
	Now    func() time.Time // default time.Now
}

// Cache is the set of workspace files on this machine's disk.
type Cache struct {
	cfg   Config
	store storage.ObjectStore
	slots chan struct{} // one token per running pull

	mu       sync.Mutex
	entries  map[string]*Entry
	inflight int64 // bytes written so far by pulls not yet installed
	pulling  int   // pulls holding a slot
	flights  map[*flight]struct{}
	closed   bool
	wg       sync.WaitGroup // pull goroutines
}

// New opens the cache directory, removes what a crashed process left behind
// and adopts every workspace copy whose etag file is intact.
func New(cfg Config, store storage.ObjectStore) (*Cache, error) {
	switch {
	case cfg.Dir == "":
		return nil, obs.E(obs.Internal, "cache directory not configured", nil)
	case cfg.Verify == nil:
		return nil, obs.E(obs.Internal, "cache file check not configured", nil)
	case store == nil:
		return nil, obs.E(obs.Internal, "cache object store not configured", nil)
	}
	if cfg.Budget <= 0 {
		cfg.Budget = 4 << 30
	}
	if cfg.IdleAfter <= 0 {
		cfg.IdleAfter = 30 * time.Minute
	}
	if cfg.MaxPulls <= 0 {
		cfg.MaxPulls = 8
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if err := os.MkdirAll(cfg.Dir, 0o755); err != nil {
		return nil, obs.E(obs.Internal, "create cache directory", err)
	}
	c := &Cache{
		cfg:     cfg,
		store:   store,
		slots:   make(chan struct{}, cfg.MaxPulls),
		entries: map[string]*Entry{},
		flights: map[*flight]struct{}{},
	}
	if err := c.load(); err != nil {
		return nil, err
	}
	return c, nil
}

// load adopts what is on disk. It removes only names this package makes, so
// a misconfigured Dir cannot cost anyone files.
func (c *Cache) load() error {
	des, err := os.ReadDir(c.cfg.Dir)
	if err != nil {
		return obs.E(obs.Internal, "list cache directory", err)
	}
	now := c.cfg.Now()
	for _, de := range des {
		name := de.Name()
		if strings.HasPrefix(name, trashPrefix) {
			if err := os.RemoveAll(filepath.Join(c.cfg.Dir, name)); err != nil {
				return obs.E(obs.Internal, "remove leftover evicted directory", err)
			}
			continue
		}
		if !de.IsDir() || !validID(name) {
			continue
		}
		e := c.newEntry(name)
		if err := e.adopt(); err != nil {
			return err
		}
		if e.cached {
			e.lastUsed = now
			c.entries[name] = e
		}
	}
	return nil
}

// Close cancels pulls nobody is waiting for any more and waits for every
// pull goroutine to end. Refresh fails with obs.ShuttingDown afterwards.
func (c *Cache) Close() {
	c.mu.Lock()
	c.closed = true
	for f := range c.flights {
		f.cancel()
	}
	c.mu.Unlock()
	c.wg.Wait()
}

// Pin marks the workspace as in use so it is never evicted, and returns its
// entry. Every successful Pin is paired with one Unpin. The entry is shared
// by everyone who pinned the workspace and must not be used after Unpin.
func (c *Cache) Pin(workspaceID string) (*Entry, error) {
	if err := CheckID(workspaceID); err != nil {
		return nil, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	e := c.entries[workspaceID]
	if e == nil {
		e = c.newEntry(workspaceID)
		c.entries[workspaceID] = e
	}
	e.pins++
	e.lastUsed = c.cfg.Now()
	return e, nil
}

func (c *Cache) newEntry(id string) *Entry {
	return &Entry{c: c, id: id, dir: filepath.Join(c.cfg.Dir, id)}
}

func removeIfPresent(path string) error {
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}
