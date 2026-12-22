package checkout

import (
	"context"
	"os"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/host"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/storage"
)

// group is the writes that go into one upload.
type group struct {
	m           *Manager
	workspaceID string
	entry       *host.Entry
	jobs        []*job
	lockWait    time.Duration // the turn's wait for the lock, on its first group
	lockSkipped bool          // the turn went on without the lock
}

// commit gets the group's writes accepted by the store, or fails them, and
// answers every job exactly once. idle is true when the group succeeded
// and had nothing to upload.
func (g *group) commit(ctx context.Context) (idle bool) {
	timings := obs.Storage{LockWait: g.lockWait, LockSkipped: g.lockSkipped}
	after, groupErr := g.pinnedAttempts(ctx, &timings)
	if groupErr != nil && obs.CodeOf(groupErr) != obs.WorkspaceTooNew {
		obs.Fail(ctx, "checkout "+g.workspaceID, groupErr)
	}
	for _, j := range g.jobs {
		obs.CallFrom(j.ctx).AddStorage(timings)
		if groupErr != nil {
			j.finish(groupErr)
		} else {
			j.finish(j.err)
		}
	}
	// Everyone has their answer. The hourly and daily copies are made now,
	// still inside this workspace's turn, so that no bot waits for them.
	if groupErr == nil {
		g.copyAccepted(ctx, after)
	}
	return groupErr == nil && after.etag == ""
}

// pinnedAttempts runs the attempts with the cached file pinned, and lets go
// of it before anyone is answered: a caller that has its answer is no longer
// using the file, so the cache is back within its budget by then unless
// another call is using something.
func (g *group) pinnedAttempts(ctx context.Context, t *obs.Storage) (accepted, error) {
	entry, err := g.m.cache.Pin(g.workspaceID)
	if err != nil {
		return accepted{}, err
	}
	defer entry.Unpin()
	g.entry = entry
	defer func() { g.entry = nil }()
	return g.attempts(ctx, t)
}

// accepted is the file the store now holds, and the routine copies of it
// that are due.
type accepted struct {
	etag   string
	copies []storage.HistoryKind
}

// copyAccepted makes the hourly and daily copies of the file just accepted,
// along with any that an earlier group owed and could not make. A copy that
// fails is logged and owed to the next accepted upload, so a passing store
// failure does not cost the workspace its copy for the hour or the day.
// Nothing acknowledged depends on these copies.
func (g *group) copyAccepted(ctx context.Context, a accepted) {
	if a.etag == "" {
		return
	}
	due := g.m.takeOwed(g.workspaceID, a.copies)
	current := storage.CurrentKey(g.workspaceID)
	now := g.m.cfg.Now()
	for _, kind := range due {
		dst, err := g.freeKey(ctx, kind, now)
		if err == nil {
			err = g.m.store.Copy(ctx, current, dst, a.etag)
		}
		if err == nil {
			continue
		}
		g.m.owe(g.workspaceID, kind)
		if obs.CodeOf(err) != obs.PushRefused {
			obs.Fail(ctx, "retained copy "+string(kind), err)
		}
	}
}

// attempts builds and uploads the group, starting again from a fresh copy
// each time the store refuses the upload. A nil return means every job's own
// result (j.err) stands: its change, if it made one, is in the store.
func (g *group) attempts(ctx context.Context, t *obs.Storage) (accepted, error) {
	work := g.entry.WorkPath()
	defer os.Remove(work)

	for attempt := 0; attempt < g.m.cfg.MaxAttempts; attempt++ {
		start := time.Now()
		state, err := g.entry.Refresh(ctx)
		t.Pull += time.Since(start)
		if err != nil {
			return accepted{}, err
		}
		if state.Stale {
			return accepted{}, obs.E(obs.StoreUnreachable, "cannot confirm the current file before writing", nil)
		}
		if !state.Exists && g.m.hooks.Missing != nil {
			if err := g.m.hooks.Missing(ctx, g.workspaceID); err != nil {
				return accepted{}, err
			}
		}

		start = time.Now()
		copies, changed, err := g.build(ctx, state, work)
		t.Apply += time.Since(start)
		if err != nil {
			return accepted{}, err
		}
		if !changed {
			return accepted{}, nil
		}
		// A marked copy is of the file as it was, so it is made before the
		// upload. The routine copies are of the file as it will be, and wait
		// until everyone has been answered.
		var before, after []storage.HistoryKind
		for _, kind := range copies {
			if kind == storage.Marked {
				before = append(before, kind)
			} else {
				after = append(after, kind)
			}
		}

		start = time.Now()
		etag, err := g.upload(ctx, state, work, before)
		if err == nil {
			if err := g.entry.Install(work, etag); err != nil {
				// The store has the write; only this machine's cache does
				// not. The next refresh downloads it. The write stands.
				obs.Fail(ctx, "install uploaded file", err)
			}
		}
		t.Push += time.Since(start)
		switch {
		case err == nil:
			return accepted{etag: etag, copies: after}, nil
		case obs.CodeOf(err) == obs.PushRefused:
			t.PushRefusals++
			obs.Event(ctx, "push_refused", "workspace", g.workspaceID, "attempt", attempt+1)
			g.reset()
		default:
			// Includes an upload whose outcome is unknown. Nothing is
			// acknowledged; a retry with the same request id settles it.
			return accepted{}, err
		}
	}
	return accepted{}, obs.Ef(obs.PushRefused, nil, "upload refused %d times in a row", g.m.cfg.MaxAttempts)
}

func (g *group) reset() {
	for _, j := range g.jobs {
		j.err, j.applied, j.wantsMark = nil, false, false
	}
}

// freeKey returns a key for a copy that does not replace an earlier one.
// Keys are named to the second, and two marked copies made within one second
// are two different states that must both survive.
func (g *group) freeKey(ctx context.Context, kind storage.HistoryKind, at time.Time) (string, error) {
	for range 120 {
		key := storage.HistoryKey(kind, g.workspaceID, at)
		_, err := g.m.store.Head(ctx, key)
		if obs.CodeOf(err) == obs.NotFound {
			return key, nil
		}
		if err != nil {
			return "", err
		}
		at = at.Add(time.Second)
	}
	return "", obs.E(obs.Internal, "no free name for a retained copy", nil)
}

// upload makes the marked copy, if one was asked for, and then replaces the
// stored file, both on the condition that it is still the file this group
// was built on. A copy that is refused means the same thing as an upload
// that is.
func (g *group) upload(ctx context.Context, state host.State, work string, copies []storage.HistoryKind) (string, error) {
	current := storage.CurrentKey(g.workspaceID)
	if state.Exists {
		now := g.m.cfg.Now()
		for _, kind := range copies {
			dst, err := g.freeKey(ctx, kind, now)
			if err != nil {
				return "", err
			}
			if err := g.m.store.Copy(ctx, current, dst, state.ETag); err != nil {
				return "", err
			}
		}
	}

	f, err := os.Open(work)
	if err != nil {
		return "", obs.E(obs.Internal, "open working copy for upload", err)
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return "", obs.E(obs.Internal, "size working copy", err)
	}
	cond := storage.PutCondition{IfMatch: state.ETag}
	if !state.Exists {
		cond = storage.PutCondition{IfAbsent: true}
	}
	return g.m.store.Put(ctx, current, f, info.Size(), cond)
}
