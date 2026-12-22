package checkout

import (
	"context"

	"github.com/rafritts/veratheon-tyrant/internal/host"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/sqlite"
)

// maxUpgrades bounds how often one read has the file upgraded. More than
// one is needed only when an older file replaced the upgraded one in
// between (a restore of an old retained copy).
const maxUpgrades = 3

// Read runs fn against the current file through a read-only connection. No
// lock is taken. Because every acknowledged write is already in the store,
// a caller always sees its own earlier writes, whichever machine answers.
//
// fn never sees a file older than the schema this binary serves
// (Schema.Behind): such a file is upgraded first through the write path,
// as the service's own change, and then read. A read that finds a file
// behind and cannot reach the store fails rather than serve it.
//
// stale is true when the store could not be reached and the answer comes
// from this machine's last copy. The caller must say so in its answer.
func (m *Manager) Read(ctx context.Context, workspaceID string, fn ReadFunc) (stale bool, err error) {
	entry, err := m.cache.Pin(workspaceID)
	if err != nil {
		return false, err
	}
	defer entry.Unpin()

	for range maxUpgrades + 1 {
		stale, behind, err := m.readOnce(ctx, workspaceID, entry, fn)
		if err != nil || !behind {
			return stale, err
		}
		if stale {
			return false, obs.E(obs.StoreUnreachable, "the file needs an upgrade and the store cannot be reached", nil)
		}
		if err := m.upgrade(ctx, workspaceID); err != nil {
			return false, err
		}
	}
	return false, obs.Ef(obs.Internal, nil, "file still behind after %d upgrades", maxUpgrades)
}

// readOnce refreshes the local copy and runs fn on it, unless the file is
// behind, in which case fn is not run.
func (m *Manager) readOnce(ctx context.Context, workspaceID string, entry *host.Entry, fn ReadFunc) (stale, behind bool, err error) {
	// Refresh records its own time on the call.
	state, err := entry.Refresh(ctx)
	if err != nil {
		return false, false, err
	}
	if !state.Exists {
		if m.hooks.Missing != nil {
			if err := m.hooks.Missing(ctx, workspaceID); err != nil {
				return false, false, err
			}
		}
		return false, false, obs.E(obs.WorkspaceNotFound, "the workspace has no file yet", nil)
	}

	db, err := sqlite.OpenRead(state.Path)
	if err != nil {
		return false, false, err
	}
	defer db.Close()
	conn, err := db.Conn(ctx)
	if err != nil {
		return false, false, obs.E(obs.Internal, "connect for reading", err)
	}
	defer conn.Close()
	if m.hooks.Schema != nil {
		behind, err := m.hooks.Schema.Behind(ctx, conn)
		if err != nil || behind {
			return state.Stale, behind, err
		}
	}
	return state.Stale, false, fn(ctx, conn)
}

// upgrade is one upgrade of a workspace's file on this machine, shared by
// every read that finds the file behind while it runs.
type upgrade struct {
	done chan struct{} // closed when err is set
	err  error
}

// upgrade has the file brought to the current schema by a group with no
// write of its own (a job with no fn), and returns when that group is
// answered. It takes the lock and uploads as any write does, keeping a
// marked copy of the file as it was; if the file is already current by the
// time the group is built (another machine, or a group just before), the
// group uploads nothing. Concurrent reads on this machine share one
// upgrade. The upgrade runs to its end even when every caller waiting on
// it has left.
func (m *Manager) upgrade(ctx context.Context, workspaceID string) error {
	m.mu.Lock()
	u, running := m.upgrading[workspaceID]
	if !running {
		u = &upgrade{done: make(chan struct{})}
		m.upgrading[workspaceID] = u
	}
	m.mu.Unlock()

	if !running {
		finish := func(err error) {
			u.err = err
			m.mu.Lock()
			delete(m.upgrading, workspaceID)
			m.mu.Unlock()
			close(u.done)
		}
		// The upgrade is shared, so it is not handed to another machine with
		// the first reader's call: it waits for the lock here.
		j := &job{ctx: context.WithoutCancel(ctx), done: make(chan error, 1), stay: true}
		if err := m.enqueue(workspaceID, j); err != nil {
			finish(err)
		} else {
			go func() { finish(<-j.done) }()
		}
	}

	select {
	case <-u.done:
		return u.err
	case <-ctx.Done():
		return obs.E(obs.Timeout, "caller left while the file was being upgraded", ctx.Err())
	}
}
