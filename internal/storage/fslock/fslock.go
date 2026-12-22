// Package fslock is a local-filesystem storage.Lock. Holds are kept in a
// small JSON file per workspace under root, serialised by an in-process mutex
// and an OS flock so multiple local processes share one authoritative lock.
package fslock

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/storage"
)

var _ storage.Lock = (*Lock)(nil)

// ReserveFor is how long a wanting claim reserves the lock.
const ReserveFor = 5 * time.Second

type record struct {
	Holder      string    `json:"holder"`
	Until       time.Time `json:"until"`
	WantedBy    string    `json:"wanted_by,omitempty"`
	WantedUntil time.Time `json:"wanted_until,omitempty"`
}

// Lock is safe for concurrent use within a process and across processes.
type Lock struct {
	root string
	mu   sync.Mutex
	now  func() time.Time
}

// New opens or creates a local lock directory under root.
func New(root string, now func() time.Time) (*Lock, error) {
	abs, err := filepath.Abs(root)
	if err != nil {
		return nil, obs.E(obs.Internal, "fslock: abs root", err)
	}
	if err := os.MkdirAll(abs, 0o700); err != nil {
		return nil, obs.E(obs.LockUnreachable, "fslock: create root", err)
	}
	if now == nil {
		now = time.Now
	}
	return &Lock{root: abs, now: now}, nil
}

func (l *Lock) withLock(ctx context.Context, workspaceID string, fn func(*record, time.Time) error) error {
	if err := ctx.Err(); err != nil {
		return obs.E(obs.LockUnreachable, "fslock: context ended", err)
	}
	safe := strings.NewReplacer("/", "_", "\\", "_", "..", "_").Replace(workspaceID)
	if safe == "" {
		return obs.E(obs.Internal, "fslock: empty workspace id", nil)
	}
	l.mu.Lock()
	defer l.mu.Unlock()

	lf, err := os.OpenFile(filepath.Join(l.root, safe+".flock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return obs.E(obs.LockUnreachable, "fslock: open flock", err)
	}
	defer func() {
		_ = syscall.Flock(int(lf.Fd()), syscall.LOCK_UN)
		_ = lf.Close()
	}()
	if err := syscall.Flock(int(lf.Fd()), syscall.LOCK_EX); err != nil {
		return obs.E(obs.LockUnreachable, "fslock: acquire flock", err)
	}

	statePath := filepath.Join(l.root, safe+".json")
	var rec record
	if b, err := os.ReadFile(statePath); err == nil {
		_ = json.Unmarshal(b, &rec)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return obs.E(obs.LockUnreachable, "fslock: read state", err)
	}
	if err := fn(&rec, l.now()); err != nil {
		return err
	}
	out, err := json.Marshal(rec)
	if err != nil {
		return obs.E(obs.Internal, "fslock: marshal state", err)
	}
	tmp, err := os.CreateTemp(l.root, ".lock-*")
	if err != nil {
		return obs.E(obs.LockUnreachable, "fslock: create temp", err)
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(out); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return obs.E(obs.LockUnreachable, "fslock: write temp", err)
	}
	_ = tmp.Close()
	if err := os.Rename(tmpName, statePath); err != nil {
		_ = os.Remove(tmpName)
		return obs.E(obs.LockUnreachable, "fslock: rename state", err)
	}
	return nil
}

func (l *Lock) Claim(ctx context.Context, workspaceID, holder string, d time.Duration, want bool) (string, error) {
	var owner string
	err := l.withLock(ctx, workspaceID, func(rec *record, now time.Time) error {
		live := rec.Holder != "" && now.Before(rec.Until)
		reservedForOther := rec.WantedBy != "" && now.Before(rec.WantedUntil) && rec.WantedBy != holder
		if (live && rec.Holder == holder) || (!live && !reservedForOther) {
			rec.Holder = holder
			rec.Until = now.Add(d)
			if !reservedForOther {
				rec.WantedBy = ""
				rec.WantedUntil = time.Time{}
			}
			owner = holder
			return nil
		}
		if want && !reservedForOther {
			rec.WantedBy = holder
			rec.WantedUntil = now.Add(ReserveFor)
		}
		if live {
			owner = rec.Holder
		} else {
			owner = rec.WantedBy
		}
		return nil
	})
	return owner, err
}

func (l *Lock) Keep(ctx context.Context, workspaceID, holder string, d time.Duration) (storage.Kept, error) {
	var kept storage.Kept
	err := l.withLock(ctx, workspaceID, func(rec *record, now time.Time) error {
		if rec.Holder != holder || !now.Before(rec.Until) {
			kept = storage.KeptLost
			return nil
		}
		rec.Until = now.Add(d)
		if rec.WantedBy != "" && now.Before(rec.WantedUntil) && rec.WantedBy != holder {
			kept = storage.KeptWanted
			return nil
		}
		kept = storage.KeptHeld
		return nil
	})
	return kept, err
}

func (l *Lock) Release(ctx context.Context, workspaceID, holder string) error {
	return l.withLock(ctx, workspaceID, func(rec *record, now time.Time) error {
		if rec.Holder == holder && now.Before(rec.Until) {
			rec.Until = now
		}
		return nil
	})
}
