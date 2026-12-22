// Package checkout is how a workspace file is changed and read.
//
// A write is a checkout of the whole file: take the courtesy lock, make the
// local copy current, apply every waiting write to a working copy, upload
// that copy on the condition that the stored file has not changed, and only
// then answer. If the upload is refused, another machine got there first:
// the working copy is thrown away and the same writes are applied again on
// top of the newer file. See VERATHEON_APP.md section 7.
//
// Two invariants, which every change to this package must keep:
//
//  1. A write is acknowledged only after the upload containing it was
//     accepted by the object store.
//  2. The installed local file is always a file the store accepted, at the
//     recorded etag. Unacknowledged changes exist only in the working copy,
//     which no reader ever opens.
package checkout

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"slices"
	"sync"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/host"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/storage"
	"github.com/rafritts/veratheon-tyrant/internal/turn"
)

// WriteFunc changes a workspace. It runs inside its own transaction on the
// working copy; returning an error rolls that transaction back and is
// returned to the caller, without affecting other writes in the group.
//
// A WriteFunc may run more than once, each time on a fresh copy of the file,
// when an upload is refused. It must therefore be a function of the database
// it is given and of nothing it changed outside it. Results are handed back
// through the closure and must be overwritten, not appended to, on each run.
type WriteFunc func(ctx context.Context, conn *sql.Conn) error

// ReadFunc reads a workspace through a read-only connection.
type ReadFunc func(ctx context.Context, conn *sql.Conn) error

// Schema is how the layer above keeps Veratheon's own tables in a file at
// the version this binary serves. Both halves come in one value, so a
// Manager that upgrades files on write cannot be built without also
// refusing to read a file it has not upgraded.
type Schema interface {
	// Prepare runs first on every working copy, in its own transaction:
	// create Veratheon's tables in a new file, upgrade them in an old one.
	// existed is false when the file did not exist in the store. upgraded
	// is true when it changed a file that existed: the change is the
	// service's own, so it is uploaded even when no write in the group
	// applies, and the file as it was is kept as a marked copy first. It
	// returns obs.WorkspaceTooNew for a file from a newer service.
	Prepare(ctx context.Context, conn *sql.Conn, existed bool) (upgraded bool, err error)

	// Behind reports a file older than Prepare brings files to. Read never
	// serves such a file: it has the file upgraded first. A file from a
	// newer service is not behind.
	Behind(ctx context.Context, conn *sql.Conn) (bool, error)
}

// Hooks are the points where the layers above take part in a checkout.
// Every hook is optional.
type Hooks struct {
	// Schema creates and upgrades Veratheon's tables; see Schema.
	Schema Schema

	// CopiesDue runs after the group's writes, in its own transaction, and
	// says which routine copies (hourly, daily) of the resulting file are
	// due. They are made after the upload is accepted and answered. It records
	// in the file that it asked, so the answer travels with the upload.
	CopiesDue func(ctx context.Context, conn *sql.Conn, now time.Time) ([]storage.HistoryKind, error)

	// NoCopies, read on the working copy after the group's writes, says the
	// file must never be copied: no routine copy and no marked copy is made
	// of it (a demo workspace's). An error fails the group.
	NoCopies func(ctx context.Context, conn *sql.Conn) (bool, error)

	// Missing runs when the store has no file for the workspace: before a
	// write would make its first file, and before a read answers that it
	// has none. An error is the answer instead, to every caller: a
	// workspace that is known to have had a file must not be given a new,
	// empty one, which would then stand in the way of putting a copy back.
	Missing func(ctx context.Context, workspaceID string) error
}

// Elsewhere hands a call to the machine that holds its workspace's lock
// (on Fly, by Fly's replay of the request). Both methods are called with
// the Manager's lock held, so they must not block.
type Elsewhere interface {
	// Sendable reports whether the call ctx belongs to could be handed to
	// another machine at all: it came in through a door that can replay
	// it, its body is small enough, and it has not been handed on before.
	Sendable(ctx context.Context) bool
	// Send arranges for the call to be sent to holder and reports whether
	// it will be: false when holder is not a machine it can send to (this
	// machine itself, or a holder that is not a machine).
	Send(ctx context.Context, holder string) bool
}

// Config sets the checkout's limits. Zero values take the defaults.
type Config struct {
	// Holder is this machine's name in the lock, which another machine
	// uses to send calls here (on Fly, from the machine's id). Empty: a
	// random name no call can be sent to.
	Holder string
	// Elsewhere hands calls to the holder. Nil: every write waits for the
	// lock here, and reserves it, so the holder lets go after its current
	// group.
	Elsewhere Elsewhere
	// Hold is how long a lock hold lasts unless kept; default 15s. A
	// machine that dies keeps its workspaces from others this long.
	Hold time.Duration
	// KeepEvery is how often a held lock is kept, and so how soon its
	// holder learns another waits for it; default 2s.
	KeepEvery   time.Duration
	LockWait    time.Duration // how long a write waits for the lock; default 30s
	IdleHold    time.Duration // how long the lock is kept after the last write, for a burst; default 5s
	MaxAttempts int           // uploads tried before a group gives up; default 6
	GroupLimit  int           // most writes applied in one upload; default 256
	Now         func() time.Time
}

func (c *Config) defaults() {
	if c.Hold == 0 {
		c.Hold = 15 * time.Second
	}
	if c.KeepEvery == 0 {
		c.KeepEvery = 2 * time.Second
	}
	if c.Holder == "" {
		c.Holder = newHolder()
	}
	if c.LockWait == 0 {
		c.LockWait = 30 * time.Second
	}
	if c.IdleHold == 0 {
		c.IdleHold = 5 * time.Second
	}
	if c.MaxAttempts == 0 {
		c.MaxAttempts = 6
	}
	if c.GroupLimit == 0 {
		c.GroupLimit = 256
	}
	if c.Now == nil {
		c.Now = time.Now
	}
}

// Manager runs checkouts for every workspace this machine is asked about.
type Manager struct {
	cfg   Config
	store storage.ObjectStore
	turns turn.Taker
	cache *host.Cache
	hooks Hooks

	// base outlives any one call: a group's upload must not be cut short
	// because the first caller in it went away.
	base   context.Context
	cancel context.CancelFunc

	mu        sync.Mutex
	queues    map[string]*queue
	ending    map[string]*queue                // a runner whose queue is gone, still letting go of the lock
	upgrading map[string]*upgrade              // one upgrade per workspace at a time on this machine; see Read
	owed      map[string][]storage.HistoryKind // routine copies that failed and are still due
	closing   bool
	draining  bool // the machine is stopping: no lock is kept for a burst
	runners   sync.WaitGroup
}

// New makes a Manager. lock may be nil, in which case every checkout runs
// without one and relies on the conditional upload alone.
func New(cfg Config, store storage.ObjectStore, lock storage.Lock, cache *host.Cache, hooks Hooks) *Manager {
	cfg.defaults()
	base, cancel := context.WithCancel(context.Background())
	return &Manager{
		cfg:       cfg,
		store:     store,
		turns:     turn.Taker{Lock: lock, Holder: cfg.Holder, Hold: cfg.Hold, KeepEvery: cfg.KeepEvery, Wait: cfg.LockWait, Stopped: obs.ShuttingDown},
		cache:     cache,
		hooks:     hooks,
		base:      base,
		cancel:    cancel,
		queues:    map[string]*queue{},
		ending:    map[string]*queue{},
		upgrading: map[string]*upgrade{},
		owed:      map[string][]storage.HistoryKind{},
	}
}

func newHolder() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return "m_" + hex.EncodeToString(b)
}

// Write applies fn to the workspace and returns once the upload containing
// it has been accepted, or with the reason it was not applied.
//
// When ctx ends first, Write returns obs.Timeout and the outcome is unknown:
// the write may still be applied. That is the same position as a lost reply,
// and a caller that retries with the same request id is safe.
func (m *Manager) Write(ctx context.Context, workspaceID string, fn WriteFunc) error {
	j := &job{ctx: ctx, fn: fn, done: make(chan error, 1)}
	if err := m.enqueue(workspaceID, j); err != nil {
		return err
	}
	select {
	case err := <-j.done:
		return err
	case <-ctx.Done():
		return obs.E(obs.Timeout, "caller left before the write was acknowledged", ctx.Err())
	}
}

// Drain is the first step of stopping: every runner lets its lock go as
// soon as the writes already waiting are in, instead of keeping it for a
// burst, so the workspace's next writes are taken by another machine. Writes
// still arrive (the doors hand new calls elsewhere while draining) and are
// served.
func (m *Manager) Drain() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.draining = true
	for _, q := range m.queues {
		q.wake()
	}
}

// Holder is this machine's name in the lock.
func (m *Manager) Holder() string { return m.cfg.Holder }

// Close stops accepting writes, lets every active checkout finish its
// upload and release its lock, and returns when they have, or when ctx ends.
// Writes cut off by ctx were never acknowledged.
func (m *Manager) Close(ctx context.Context) {
	m.mu.Lock()
	m.closing = true
	for _, q := range m.queues {
		q.wake()
	}
	m.mu.Unlock()

	finished := make(chan struct{})
	go func() {
		m.runners.Wait()
		close(finished)
	}()
	select {
	case <-finished:
	case <-ctx.Done():
	}
	m.cancel()
}

// Idle returns when this machine has no checkout running for workspaceID:
// every write answered and the routine copies that follow the answers made.
// The lock may be released a moment later. A runner stays IdleHold after its last write, so this
// waits at least that long after a write. It returns obs.Timeout if ctx ends
// first.
func (m *Manager) Idle(ctx context.Context, workspaceID string) error {
	m.mu.Lock()
	q, ok := m.queues[workspaceID]
	m.mu.Unlock()
	if !ok {
		return nil
	}
	select {
	case <-q.stopped:
		return nil
	case <-ctx.Done():
		return obs.E(obs.Timeout, "checkout still running", ctx.Err())
	}
}

// Active reports the workspaces with a checkout in progress and how many
// writes each has waiting. It feeds /debug/state.
func (m *Manager) Active() map[string]int {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make(map[string]int, len(m.queues))
	for id, q := range m.queues {
		out[id] = len(q.waiting)
	}
	return out
}

// owe records a routine copy that could not be made. It is kept in memory
// only: a machine that stops forgets it, and the copy is next due within
// the hour or the day anyway.
func (m *Manager) owe(workspaceID string, kind storage.HistoryKind) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !slices.Contains(m.owed[workspaceID], kind) {
		m.owed[workspaceID] = append(m.owed[workspaceID], kind)
	}
}

// takeOwed returns the copies due now together with any still owed, and
// clears what was owed.
func (m *Manager) takeOwed(workspaceID string, due []storage.HistoryKind) []storage.HistoryKind {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := slices.Clone(due)
	for _, kind := range m.owed[workspaceID] {
		if !slices.Contains(out, kind) {
			out = append(out, kind)
		}
	}
	delete(m.owed, workspaceID)
	return out
}
