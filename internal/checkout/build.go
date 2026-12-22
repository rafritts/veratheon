package checkout

import (
	"context"
	"database/sql"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/host"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/sqlite"
	"github.com/rafritts/veratheon-tyrant/internal/storage"
)

type jobKey struct{}

// KeepMarkedCopy, called from inside a WriteFunc, asks that the file as it
// was before this group be kept as a marked copy. Use it before anything
// destructive, such as dropping a table. It has no effect if the write then
// fails.
func KeepMarkedCopy(ctx context.Context) {
	if j, ok := ctx.Value(jobKey{}).(*job); ok {
		j.wantsMark = true
	}
}

// build makes the working copy: a copy of the installed file with every job
// in the group applied, each in its own transaction, in arrival order.
//
// changed is false when neither a job nor the schema upgrade made a change,
// in which case there is nothing to upload. An upgrade is kept even when no
// job applies: it is the service's change, not a caller's, and a group of
// upgrades alone (see Manager.Read) has no jobs that apply at all. An error
// means the group as a whole cannot proceed.
func (g *group) build(ctx context.Context, state host.State, work string) (copies []storage.HistoryKind, changed bool, err error) {
	if err := startWorkingCopy(state, work); err != nil {
		return nil, false, err
	}
	db, err := sqlite.OpenWork(work)
	if err != nil {
		return nil, false, err
	}
	defer db.Close()
	conn, err := db.Conn(ctx)
	if err != nil {
		return nil, false, obs.E(obs.Internal, "connect to working copy", err)
	}
	defer conn.Close()

	keepMarked := false
	if g.m.hooks.Schema != nil {
		err := inTx(ctx, conn, func(ctx context.Context, conn *sql.Conn) error {
			var err error
			keepMarked, err = g.m.hooks.Schema.Prepare(ctx, conn, state.Exists)
			return err
		})
		if err != nil {
			return nil, false, err
		}
	}
	changed = keepMarked

	for _, j := range g.jobs {
		if j.ctx.Err() != nil {
			j.err = obs.E(obs.Timeout, "caller left before the write was applied", j.ctx.Err())
			continue
		}
		if j.fn == nil {
			// An upgrade asked for by a read: Prepare above was all of it.
			continue
		}
		j.err = inTx(context.WithValue(j.ctx, jobKey{}, j), conn, j.fn)
		j.applied = j.err == nil
		if j.applied {
			changed = true
			keepMarked = keepMarked || j.wantsMark
		}
	}
	if !changed {
		return nil, false, nil
	}

	if g.m.hooks.CopiesDue != nil {
		err := inTx(ctx, conn, func(ctx context.Context, conn *sql.Conn) error {
			var err error
			copies, err = g.m.hooks.CopiesDue(ctx, conn, g.m.cfg.Now())
			return err
		})
		if err != nil {
			return nil, false, err
		}
	}
	if keepMarked && !slices.Contains(copies, storage.Marked) {
		copies = append(copies, storage.Marked)
	}
	if g.m.hooks.NoCopies != nil && len(copies) > 0 {
		none, err := g.m.hooks.NoCopies(ctx, conn)
		if err != nil {
			return nil, false, err
		}
		if none {
			copies = nil
		}
	}

	// Closing is what makes the file on disk complete; a failure here means
	// the bytes about to be uploaded cannot be trusted.
	if err := conn.Close(); err != nil {
		return nil, false, obs.E(obs.Internal, "close working copy connection", err)
	}
	if err := db.Close(); err != nil {
		return nil, false, obs.E(obs.Internal, "close working copy", err)
	}
	return copies, true, nil
}

// startWorkingCopy puts a private copy of the installed file at work, or
// clears the way for a new file when the workspace has none yet.
func startWorkingCopy(state host.State, work string) error {
	_ = os.Remove(work)
	_ = os.Remove(work + "-journal")
	if !state.Exists {
		return nil
	}
	src, err := os.Open(state.Path)
	if err != nil {
		return obs.E(obs.Internal, "open installed file", err)
	}
	defer src.Close()
	dst, err := os.OpenFile(work, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return obs.E(obs.Internal, "create working copy", err)
	}
	if _, err := io.Copy(dst, src); err != nil {
		dst.Close()
		return obs.E(obs.Internal, "copy installed file", err)
	}
	if err := dst.Close(); err != nil {
		return obs.E(obs.Internal, "finish working copy", err)
	}
	return nil
}

// inTx runs fn in its own transaction on conn. A panic in fn is turned into
// an error so that one bad write cannot take the group, or the process, down.
func inTx(ctx context.Context, conn *sql.Conn, fn func(context.Context, *sql.Conn) error) (err error) {
	if _, err := conn.ExecContext(ctx, "BEGIN IMMEDIATE"); err != nil {
		return obs.E(obs.Internal, "begin transaction", err)
	}
	defer func() {
		if r := recover(); r != nil {
			err = obs.E(obs.Internal, "write panicked", fmt.Errorf("%v", r))
		}
		if err != nil {
			// The caller's context may already be over; the rollback must
			// still happen.
			// SQLite may have rolled back already: it does when it
			// interrupts a statement that writes (a time limit). Then the
			// write's own error is the one to report.
			if _, rbErr := conn.ExecContext(context.WithoutCancel(ctx), "ROLLBACK"); rbErr != nil &&
				!strings.Contains(rbErr.Error(), "no transaction is active") {
				err = obs.E(obs.Internal, "roll back after a failed write", rbErr)
			}
		}
	}()
	if err := fn(ctx, conn); err != nil {
		return err
	}
	if _, err := conn.ExecContext(ctx, "COMMIT"); err != nil {
		return obs.E(obs.Internal, "commit", err)
	}
	return nil
}
