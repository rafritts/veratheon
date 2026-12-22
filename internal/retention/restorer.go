package retention

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"os"
	"sync"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/storage"
	"github.com/rafritts/veratheon-tyrant/internal/turn"
)

// Alerter raises an alert for the maintainer. It carries no free text: an
// alert is a kind and an opaque workspace id.
type Alerter interface {
	Raise(ctx context.Context, kind, workspaceID string)
}

// Alert kinds raised here.
const (
	AlertDamaged           = "workspace_damaged"            // a damaged file was set aside and a good copy restored
	AlertDamagedUnrestored = "workspace_damaged_unrestored" // no retained copy passed its check
)

// LogAlerter raises alerts as log lines. It stands in until alerts are
// written to Supabase.
type LogAlerter struct{}

func (LogAlerter) Raise(ctx context.Context, kind, workspaceID string) {
	obs.Log(ctx).Warn("alert", "kind", kind, "workspace", workspaceID)
}

// Config sets up a Restorer. Zero durations take the checkout's defaults.
type Config struct {
	Store storage.ObjectStore // required
	Lock  storage.Lock        // nil: proceed on the conditional upload alone
	// Verify checks a downloaded file; wire sqlite.Verify. Required.
	Verify func(path string) error
	// Scratch is a local directory for downloads being checked. Required.
	Scratch  string
	Alerter  Alerter // default LogAlerter
	Hold     time.Duration
	LockWait time.Duration
	// RepairBackoff is how long after a failed repair a new damage report
	// is ignored, so a workspace with no good copy is not downloaded again
	// on every call. Default 10 minutes.
	RepairBackoff time.Duration
	Now           func() time.Time
}

// Restorer replaces a workspace's current file with a retained copy, by the
// human's choice (Restore) or because the current file is damaged (Repair).
type Restorer struct {
	cfg   Config
	turns turn.Taker

	mu      sync.Mutex
	repairs map[string]*repairState
	wg      sync.WaitGroup
}

// New makes a Restorer.
func New(cfg Config) (*Restorer, error) {
	if cfg.Store == nil || cfg.Verify == nil || cfg.Scratch == "" {
		return nil, obs.E(obs.Internal, "retention: incomplete config", nil)
	}
	if err := os.MkdirAll(cfg.Scratch, 0o755); err != nil {
		return nil, obs.E(obs.Internal, "create restore scratch directory", err)
	}
	if cfg.Alerter == nil {
		cfg.Alerter = LogAlerter{}
	}
	if cfg.Hold == 0 {
		cfg.Hold = 60 * time.Second
	}
	if cfg.LockWait == 0 {
		cfg.LockWait = 30 * time.Second
	}
	if cfg.RepairBackoff == 0 {
		cfg.RepairBackoff = 10 * time.Minute
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	turns := turn.Taker{Lock: cfg.Lock, Holder: "r_" + hex.EncodeToString(b), Hold: cfg.Hold, Wait: cfg.LockWait, Stopped: obs.Timeout}
	return &Restorer{cfg: cfg, turns: turns, repairs: map[string]*repairState{}}, nil
}

// maxReplaceAttempts bounds how often a replacement is redone because a
// write landed between reading current.sqlite and replacing it, which only
// happens when the lock was unreachable or lapsed.
const maxReplaceAttempts = 4

// Restore puts a retained copy back as the workspace's current file:
// take the lock, keep the current file as a marked copy, check the chosen
// copy, replace current.sqlite with it on the condition that it is still the
// file just marked, release the lock. It returns the marked copy's key, or
// "" when the workspace had no file.
//
// Every machine's cache stays correct without being told: their next call
// makes a conditional fetch with their etag, which no longer matches.
//
// The replacement is a conditional upload of the checked bytes rather than a
// copy inside the store, because ObjectStore.Copy can only be conditioned on
// its source, and an unconditional overwrite of current.sqlite could discard
// an acknowledged write made while the lock was unreachable.
func (r *Restorer) Restore(ctx context.Context, workspaceID, copyKey string) (marked string, err error) {
	kind, ok := copyOf(workspaceID, copyKey)
	if !ok {
		return "", obs.E(obs.BadRequest, "restore from a key that is not a retained copy of this workspace", nil)
	}
	return r.restore(ctx, workspaceID, r.cfg.Store, copyKey, string(kind))
}

// Source is somewhere besides the main bucket that holds copies of
// workspace files: the second provider (offsite.Job).
type Source interface {
	// Holds says whether key is one of its copies of workspaceID.
	Holds(workspaceID, key string) bool
	Get(ctx context.Context, key, ifNoneMatch string, w io.Writer) (storage.Object, bool, error)
}

// RestoreFrom is Restore with a copy held by src: the same lock, marked
// copy, check and conditional replacement. It works when current.sqlite is
// missing, which is when such a copy is most needed.
func (r *Restorer) RestoreFrom(ctx context.Context, workspaceID string, src Source, key string) (marked string, err error) {
	if !src.Holds(workspaceID, key) {
		return "", obs.E(obs.BadRequest, "restore from a key that is not a copy of this workspace", nil)
	}
	return r.restore(ctx, workspaceID, src, key, "offsite")
}

// getter is the half of a store a restore reads the chosen copy through.
type getter interface {
	Get(ctx context.Context, key, ifNoneMatch string, w io.Writer) (storage.Object, bool, error)
}

func (r *Restorer) restore(ctx context.Context, workspaceID string, src getter, copyKey, kind string) (marked string, err error) {
	t, err := r.turns.Take(ctx, workspaceID, nil)
	if err != nil {
		return "", err
	}
	defer t.Release()

	current := storage.CurrentKey(workspaceID)
	var path string
	defer func() { removeScratch(path) }()
	for range maxReplaceAttempts {
		cur, exists, err := r.head(ctx, current)
		if err != nil {
			return "", err
		}
		marked = ""
		if exists {
			if marked, err = r.freeMarkedKey(ctx, workspaceID); err != nil {
				return "", err
			}
			if err := r.cfg.Store.Copy(ctx, current, marked, cur.ETag); err != nil {
				if obs.CodeOf(err) == obs.PushRefused {
					continue
				}
				return "", err
			}
		}
		if path == "" {
			if path, _, err = r.fetchChecked(ctx, src, copyKey); err != nil {
				return "", err
			}
		}
		_, err = r.replace(ctx, current, path, cur.ETag, exists)
		switch obs.CodeOf(err) {
		case obs.OK:
			obs.Event(ctx, "workspace_restored", "workspace", workspaceID, "kind", kind, "replaced", exists)
			return marked, nil
		case obs.PushRefused:
			continue
		default:
			return "", err
		}
	}
	return "", obs.Ef(obs.PushRefused, nil, "restore refused %d times in a row", maxReplaceAttempts)
}

// freeMarkedKey names a marked copy that does not exist yet. Keys have
// one-second resolution, and a mark made in the same second as another, or
// as the copy being restored, must not overwrite it.
func (r *Restorer) freeMarkedKey(ctx context.Context, workspaceID string) (string, error) {
	at := r.cfg.Now()
	for range 120 {
		key := storage.HistoryKey(storage.Marked, workspaceID, at)
		_, taken, err := r.head(ctx, key)
		if err != nil || !taken {
			return key, err
		}
		at = at.Add(time.Second)
	}
	return "", obs.E(obs.Conflict, "no free marked copy key within 120 seconds", nil)
}

// head returns current.sqlite's metadata, and false when there is none.
func (r *Restorer) head(ctx context.Context, key string) (storage.Object, bool, error) {
	o, err := r.cfg.Store.Head(ctx, key)
	switch obs.CodeOf(err) {
	case obs.OK:
		return o, true, nil
	case obs.NotFound:
		return storage.Object{}, false, nil
	}
	return storage.Object{}, false, err
}

// fetch downloads key from src into a scratch file. The caller removes it.
func (r *Restorer) fetch(ctx context.Context, src getter, key string) (string, storage.Object, error) {
	f, err := os.CreateTemp(r.cfg.Scratch, ".restore-*")
	if err != nil {
		return "", storage.Object{}, obs.E(obs.Internal, "create restore scratch file", err)
	}
	path := f.Name()
	obj, _, gerr := src.Get(ctx, key, "", f)
	cerr := f.Close()
	if gerr == nil && cerr != nil {
		gerr = obs.E(obs.Internal, "close restore scratch file", cerr)
	}
	if gerr != nil {
		removeScratch(path)
		return "", storage.Object{}, gerr
	}
	return path, obj, nil
}

// fetchChecked is fetch followed by the integrity check. A file that fails
// it is reported as obs.WorkspaceDamaged.
func (r *Restorer) fetchChecked(ctx context.Context, src getter, key string) (string, storage.Object, error) {
	path, obj, err := r.fetch(ctx, src, key)
	if err != nil {
		return "", storage.Object{}, err
	}
	if verr := r.cfg.Verify(path); verr != nil {
		removeScratch(path)
		return "", storage.Object{}, obs.E(obs.WorkspaceDamaged, "check retained copy", verr)
	}
	return path, obj, nil
}

// replace uploads the file at path as current.sqlite, provided current is
// still at ifMatch, or still absent when it did not exist.
func (r *Restorer) replace(ctx context.Context, current, path, ifMatch string, exists bool) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", obs.E(obs.Internal, "open checked copy", err)
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return "", obs.E(obs.Internal, "size checked copy", err)
	}
	cond := storage.PutCondition{IfMatch: ifMatch}
	if !exists {
		cond = storage.PutCondition{IfAbsent: true}
	}
	return r.cfg.Store.Put(ctx, current, f, info.Size(), cond)
}

func removeScratch(path string) {
	if path == "" {
		return
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		obs.Fail(context.Background(), "remove restore scratch file", obs.E(obs.Internal, "remove scratch", err))
	}
}
