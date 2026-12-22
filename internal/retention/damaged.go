package retention

import (
	"context"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/storage"
)

// repairState is one workspace's repair on this machine.
type repairState struct {
	running  bool
	failedAt time.Time // zero unless the last repair failed
}

// OnDamaged is what the checkout's caller invokes when a Read or Write
// returns obs.WorkspaceDamaged. It starts a repair in the background, unless
// one is running or the last one failed within RepairBackoff, and returns at
// once so the caller can tell the bot to retry shortly.
//
// Until the repair succeeds the workspace is not served: every machine's
// pull of the damaged file fails its check and is not installed, so Read and
// Write keep returning obs.WorkspaceDamaged. Refuse covers the one machine
// that may still hold a copy it built itself.
func (r *Restorer) OnDamaged(ctx context.Context, workspaceID string) {
	r.mu.Lock()
	st := r.repairs[workspaceID]
	if st == nil {
		st = &repairState{}
		r.repairs[workspaceID] = st
	}
	if st.running || (!st.failedAt.IsZero() && r.cfg.Now().Sub(st.failedAt) < r.cfg.RepairBackoff) {
		r.mu.Unlock()
		return
	}
	st.running = true
	r.wg.Add(1)
	r.mu.Unlock()

	go func() {
		defer r.wg.Done()
		err := r.Repair(context.WithoutCancel(ctx), workspaceID)
		r.mu.Lock()
		defer r.mu.Unlock()
		st.running = false
		if err != nil {
			st.failedAt = r.cfg.Now()
			obs.Fail(ctx, "repair damaged workspace "+workspaceID, err)
			return
		}
		delete(r.repairs, workspaceID)
	}()
}

// Refuse returns obs.WorkspaceDamaged while this machine is repairing the
// workspace. The caller checks it before serving. After a failed repair it
// lets calls through again: they fail their own check on the damaged file,
// and that report is what starts the next attempt once the backoff is over.
func (r *Restorer) Refuse(workspaceID string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if st := r.repairs[workspaceID]; st != nil && st.running {
		return obs.E(obs.WorkspaceDamaged, "workspace is being repaired", nil)
	}
	return nil
}

// Wait returns when every background repair has finished.
func (r *Restorer) Wait() { r.wg.Wait() }

// Repair handles a damaged current.sqlite: download it and check it again
// (another machine may have repaired it already, or the first download was
// at fault), set it aside under damaged/, put back the newest retained copy
// that passes its check, and raise an alert. The newest routine copy is of
// the file as the last write that made one left it, so a repair loses at
// most the writes since then. It returns obs.WorkspaceDamaged
// when no retained copy passes.
func (r *Restorer) Repair(ctx context.Context, workspaceID string) error {
	t, err := r.turns.Take(ctx, workspaceID, nil)
	if err != nil {
		return err
	}
	defer t.Release()

	current := storage.CurrentKey(workspaceID)
	for range maxReplaceAttempts {
		done, err := r.repairOnce(ctx, workspaceID, current)
		if err != nil || done {
			return err
		}
	}
	return obs.Ef(obs.PushRefused, nil, "repair refused %d times in a row", maxReplaceAttempts)
}

// repairOnce returns done=false when current.sqlite changed underneath it
// and the repair must look again.
func (r *Restorer) repairOnce(ctx context.Context, workspaceID, current string) (done bool, err error) {
	path, obj, err := r.fetch(ctx, r.cfg.Store, current)
	switch obs.CodeOf(err) {
	case obs.OK:
	case obs.NotFound:
		return true, nil
	default:
		return false, err
	}
	verr := r.cfg.Verify(path)
	removeScratch(path)
	if verr == nil {
		obs.Event(ctx, "damage_not_confirmed", "workspace", workspaceID)
		return true, nil
	}

	damaged := storage.DamagedKey(workspaceID, r.cfg.Now())
	if err := r.cfg.Store.Copy(ctx, current, damaged, obj.ETag); err != nil {
		if obs.CodeOf(err) == obs.PushRefused {
			return false, nil
		}
		return false, err
	}
	obs.Event(ctx, "workspace_set_aside", "workspace", workspaceID)

	copies, err := List(ctx, r.cfg.Store, workspaceID)
	if err != nil {
		return false, err
	}
	for _, c := range copies {
		// Routine copies are of the file just accepted, so the newest is
		// often the damaged file itself, byte for byte. Equal etags within
		// one bucket mean equal bytes; skip it without downloading it.
		if c.ETag != "" && c.ETag == obj.ETag {
			obs.Event(ctx, "retained_copy_damaged", "workspace", workspaceID, "kind", string(c.Kind))
			continue
		}
		good, _, err := r.fetchChecked(ctx, r.cfg.Store, c.Key)
		if obs.CodeOf(err) == obs.WorkspaceDamaged {
			obs.Event(ctx, "retained_copy_damaged", "workspace", workspaceID, "kind", string(c.Kind))
			continue
		}
		if err != nil {
			return false, err
		}
		_, err = r.replace(ctx, current, good, obj.ETag, true)
		removeScratch(good)
		switch obs.CodeOf(err) {
		case obs.OK:
			obs.Event(ctx, "workspace_repaired", "workspace", workspaceID, "kind", string(c.Kind),
				"copy_age_s", int64(r.cfg.Now().Sub(c.At).Seconds()))
			r.cfg.Alerter.Raise(ctx, AlertDamaged, workspaceID)
			return true, nil
		case obs.PushRefused:
			return false, nil
		default:
			return false, err
		}
	}
	r.cfg.Alerter.Raise(ctx, AlertDamagedUnrestored, workspaceID)
	return true, obs.E(obs.WorkspaceDamaged, "no retained copy passed its check", nil)
}
