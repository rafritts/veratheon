package host

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

// trashPrefix names an evicted directory renamed aside to be removed outside
// the lock. Workspace ids cannot start with ".", so it never collides.
const trashPrefix = ".evict-"

const (
	reasonIdle   = "idle"
	reasonBudget = "budget"
)

// victim is an entry taken out of the cache, whose files still need removing.
type victim struct {
	id     string
	trash  string // "" when the entry had no directory
	size   int64
	reason string
	cached bool
}

// Run evicts in the background until ctx is done: entries unpinned and idle
// for IdleAfter, and the least recently used unpinned entries while the
// cache is over its budget. It starts no goroutines of its own.
func (c *Cache) Run(ctx context.Context) {
	every := min(c.cfg.IdleAfter/4, time.Minute)
	every = max(every, 10*time.Millisecond)
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			c.sweep()
		}
	}
}

func (c *Cache) sweep() {
	c.mu.Lock()
	victims := c.evictLocked(c.cfg.Now(), true)
	c.mu.Unlock()
	c.remove(victims)
}

// reserve counts n more downloaded bytes and makes room for them.
func (c *Cache) reserve(w *pullWriter, n int64) {
	c.mu.Lock()
	c.inflight += n
	w.reserved += n
	victims := c.evictLocked(c.cfg.Now(), false)
	c.mu.Unlock()
	c.remove(victims)
}

// evictLocked takes entries out of the map: idle ones when idle is set, then
// least recently used ones until the total fits the budget. If everything
// left is pinned the cache stays over budget; the budget yields to calls in
// progress.
func (c *Cache) evictLocked(now time.Time, idle bool) []victim {
	var out []victim
	if idle {
		for _, e := range c.entries {
			if evictable(e) && now.Sub(e.lastUsed) >= c.cfg.IdleAfter {
				out = append(out, c.takeLocked(e, reasonIdle))
			}
		}
	}
	total := c.inflight
	var lru []*Entry
	for _, e := range c.entries {
		total += e.size
		if evictable(e) && e.cached {
			lru = append(lru, e)
		}
	}
	if total <= c.cfg.Budget {
		return out
	}
	sort.Slice(lru, func(i, j int) bool {
		if !lru[i].lastUsed.Equal(lru[j].lastUsed) {
			return lru[i].lastUsed.Before(lru[j].lastUsed)
		}
		return lru[i].id < lru[j].id
	})
	for _, e := range lru {
		if total <= c.cfg.Budget {
			break
		}
		total -= e.size
		out = append(out, c.takeLocked(e, reasonBudget))
	}
	return out
}

// evictable: no one has it pinned and no pull, even an abandoned one, is
// still writing into its directory.
func evictable(e *Entry) bool { return e.pins == 0 && e.pulls == 0 }

// takeLocked removes e from the map and renames its directory aside, so a
// new Pin of the same workspace starts from an empty directory at once.
func (c *Cache) takeLocked(e *Entry, reason string) victim {
	delete(c.entries, e.id)
	v := victim{id: e.id, size: e.size, reason: reason, cached: e.cached}
	trash := filepath.Join(c.cfg.Dir, trashPrefix+randHex())
	switch err := os.Rename(e.dir, trash); {
	case err == nil:
		v.trash = trash
	case !errors.Is(err, fs.ErrNotExist):
		// Left in place, the files are adopted or replaced by the next pull.
		obs.Fail(context.Background(), "evict workspace "+e.id,
			obs.E(obs.Internal, "move evicted directory aside", err))
	}
	return v
}

func (c *Cache) remove(victims []victim) {
	ctx := context.Background()
	for _, v := range victims {
		if v.trash != "" {
			if err := os.RemoveAll(v.trash); err != nil {
				obs.Fail(ctx, "evict workspace "+v.id, obs.E(obs.Internal, "remove evicted directory", err))
			}
		}
		if v.cached {
			obs.Event(ctx, "cache_evict", "workspace", v.id, "reason", v.reason, "bytes", v.size)
		}
	}
}
