package workspace

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/rafritts/veratheon/internal/limits"
	"github.com/rafritts/veratheon/internal/mcp/answer"
	"github.com/rafritts/veratheon/internal/obs"
	"github.com/rafritts/veratheon/internal/store"
)

var (
	errReplay    = obs.E(obs.OK, "answered from the log", nil)
	errDryRun    = obs.E(obs.OK, "dry run rolled back", nil)
	errUnchanged = obs.E(obs.OK, "nothing changed, rolled back", nil)
)

func (s *Service) write(ctx context.Context, req Request, op Op, start time.Time) result {
	var r result
	var carried []string
	var dryRow, capRow pending
	var newHuman string

	fn := func(ctx context.Context, conn *sql.Conn) error {
		r, carried, dryRow, capRow, newHuman = result{}, nil, pending{}, pending{}, ""
		now := s.cfg.Now()
		if err := store.EnsureWorkspaceID(ctx, conn, req.WorkspaceID); err != nil {
			return err
		}
		ids, err := s.carry(ctx, conn, req.WorkspaceID)
		if err != nil {
			return err
		}
		carried = ids
		if _, err := store.FoldLog(ctx, conn, now, s.cfg.ReplayWindow); err != nil {
			return err
		}
		if _, err := store.PruneKept(ctx, conn, now, limits.PrunePerWrite); err != nil {
			return err
		}

		caller, recorded, err := resolve(ctx, conn, req.Credential, now)
		if err != nil {
			return err
		}
		if !recorded {
			p, err := store.EnsurePrincipal(ctx, conn, caller.ID, caller.Name, caller.Kind, now)
			if err != nil {
				return err
			}
			caller.Name = p.Name
			if caller.Kind == store.KindHuman {
				newHuman = caller.ID
			}
		}
		r.caller = caller
		replay, ok, err := s.storedAnswer(ctx, conn, req, caller, now)
		if err != nil {
			return err
		} else if ok {
			r.answer = replay
			return errReplay
		}
		if replay.Refused() {
			r.answer = replay
		} else if refused, err := standingRefusal(ctx, conn, op); err != nil {
			return err
		} else if refused != nil {
			r.answer = answer.Answer{Refusal: refused}
		} else if err := s.runInSavepoint(ctx, conn, req, op, now, &r); err != nil {
			if obs.CodeOf(err) == obs.SizeCap && r.answer.Refused() {
				capRow = pending{entry: s.entry(req, r, store.ModeWrite, start, now)}
				capRow.entry.Answer, capRow.entry.CallDigest = "", ""
			}
			return err
		}

		row := s.entry(req, r, modeOf(req), start, now)
		if req.DryRun {
			dryRow = pending{entry: row, humanID: newHuman}
			return errDryRun
		}
		if r.unchanged {
			row.Answer, row.CallDigest = "", ""
			if !quietRun(req, r) {
				dryRow = pending{entry: row, humanID: newHuman}
			}
			return errUnchanged
		}
		return store.InsertLog(ctx, conn, row)
	}

	err := s.mgr.Write(ctx, req.WorkspaceID, fn)
	switch {
	case err == nil:
		s.buf.ack(req.WorkspaceID, carried)
		r.marks.keep()
		return r
	case errors.Is(err, errReplay):
		return r
	case errors.Is(err, errDryRun), errors.Is(err, errUnchanged):
		if dryRow.entry.ID != "" {
			s.buf.add(req.WorkspaceID, dryRow, s.cfg.Now())
		}
		return r
	case obs.CodeOf(err) == obs.SizeCap && capRow.entry.ID != "":
		s.buf.add(req.WorkspaceID, capRow, s.cfg.Now())
		return result{answer: failure(ctx, req, err)}
	default:
		return result{answer: failure(ctx, req, err)}
	}
}

func (s *Service) runInSavepoint(ctx context.Context, conn *sql.Conn, req Request, op Op, now time.Time, r *result) error {
	var explain func(error) error
	lift := func() {}
	if s.cfg.Limit != nil {
		var err error
		if explain, lift, err = s.cfg.Limit(ctx, conn, req.WorkspaceID); err != nil {
			return err
		}
	}
	defer lift()
	if _, err := conn.ExecContext(ctx, `SAVEPOINT op`); err != nil {
		return obs.E(obs.Internal, "begin op savepoint", err)
	}
	tx := s.newTx(conn, req, r.caller, now, false)
	tx.explain = explain
	r.answer = runOp(ctx, req, op, tx, explain)
	lift()
	if r.answer.Refused() {
		if _, err := conn.ExecContext(ctx, `ROLLBACK TO op`); err != nil {
			if r.answer.Code() == obs.Timeout {
				return obs.E(obs.Timeout, "op timed out and SQLite rolled the transaction back", err)
			}
			if r.answer.Code() == obs.SizeCap {
				return obs.E(obs.SizeCap, "write refused at the size cap and SQLite rolled the transaction back", said(r.answer.Refusal.Why))
			}
			return obs.E(obs.Internal, "roll back refused op", err)
		}
	}
	if _, err := conn.ExecContext(ctx, `RELEASE op`); err != nil {
		return obs.E(obs.Internal, "release op savepoint", err)
	}
	r.counts, r.via = tx.counts, tx.via()
	if !r.answer.Refused() {
		r.marks = tx.pending()
	}
	r.unchanged = tx.unchanged && (!r.answer.Refused() || tx.quiet)
	if r.answer.Refused() {
		r.counts.RowsChanged = 0
	}
	return nil
}

func modeOf(req Request) string {
	if req.DryRun {
		return store.ModeDryRun
	}
	return store.ModeWrite
}

type said string

func (s said) Error() string { return "refusal" }
func (s said) Say() string   { return string(s) }
