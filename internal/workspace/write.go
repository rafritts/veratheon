package workspace

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/limits"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
)

// Sentinels a write function returns to roll its transaction back on
// purpose. The checkout uploads nothing for a write that returned an error.
// Their code is OK: neither is a failure, and neither reaches a caller.
var (
	errReplay = obs.E(obs.OK, "answered from the log", nil)
	errDryRun = obs.E(obs.OK, "dry run rolled back", nil)
	// errUnchanged rolls back a write that changed nothing (Tx.Unchanged).
	errUnchanged = obs.E(obs.OK, "nothing changed, rolled back", nil)
)

// write runs a mutating op inside one checkout write. The refusal, the log
// row and the change all travel in the same transaction, so a refusal is a
// write and is uploaded like one.
func (s *Service) write(ctx context.Context, req Request, op Op, start time.Time) result {
	// r and carried belong to the latest run of fn; a refused upload runs
	// it again on a fresh copy, so each run starts them over.
	var r result
	var carried []string
	var dryRow, capRow pending
	var newHuman string // a human first recorded by this run, which a rollback undoes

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

		caller, recorded, err := resolve(ctx, conn, req.WorkspaceID, req.Credential, now)
		switch {
		case err != nil && !isCredentialRefusal(err):
			return err
		case err != nil:
			if req.Credential.PAT != nil {
				// A PAT for a workspace whose file has never had anyone in
				// it must not bring the file into being.
				exists, herr := store.HasPrincipals(ctx, conn)
				if herr != nil {
					return herr
				}
				if !exists {
					return obs.E(obs.WorkspaceNotFound, "PAT for a workspace with no file", nil)
				}
			}
			r.answer = refusal(err)
		default:
			if k := req.Credential.staffKind(); !recorded && k != "" {
				// Veratheon's own principals never count toward a cap.
				if _, err := store.EnsureStaff(ctx, conn, k, now); err != nil {
					return err
				}
			} else if !recorded {
				// The cap on humans was the API's to check, by seat.
				p, err := store.EnsureHuman(ctx, conn, caller.ID, now)
				if err != nil {
					return err
				}
				caller.Name = p.Name
				newHuman = caller.ID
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
				// The request id answered another call: logged like any
				// refusal, in this transaction.
				r.answer = replay
			} else if refused, err := standingRefusal(ctx, conn, op); err != nil {
				return err
			} else if refused != nil {
				// Logged like any refusal, in this transaction.
				r.answer = answer.Answer{Refusal: refused}
			} else if err := s.runInSavepoint(ctx, conn, req, op, now, &r); err != nil {
				if obs.CodeOf(err) == obs.SizeCap && r.answer.Refused() {
					// SQLite rolled the whole transaction back at the size
					// cap, so this refusal cannot be logged in it. Its row
					// goes to the read-log buffer instead and reaches v_log
					// with the next write that succeeds (or the timed
					// flush, which writes log rows only and is not capped).
					// No answer is kept with it: a retry once there is
					// room must run, not be answered with this refusal.
					capRow = pending{entry: s.entry(req, r, store.ModeWrite, start, now)}
					capRow.entry.Answer, capRow.entry.CallDigest = "", ""
				}
				return err
			}
		}

		row := s.entry(req, r, modeOf(req), start, now)
		// A dry run and a write that changed nothing are rolled back; the
		// row waits with the read rows, recording the human with it if this
		// was the human's first call.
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
		// The checkout failed, or the caller left (obs.Timeout), in which
		// case fn may still be running and r must not be read. Either way
		// nothing can be logged in the file.
		return result{answer: failure(ctx, req, err)}
	}
}

// runInSavepoint runs the op so that a refusal or a failure leaves none of
// its partial changes behind, while the log row written after it stays.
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
	tx := s.newTx(ctx, conn, req, r.caller, now, false)
	tx.explain = explain
	r.answer = runOp(ctx, req, op, tx, explain)
	lift()
	if r.answer.Refused() {
		if _, err := conn.ExecContext(ctx, `ROLLBACK TO op`); err != nil {
			// SQLite rolls the whole transaction back when it interrupts a
			// statement that writes, so an op stopped by its time limit
			// leaves no savepoint behind. The write fails as a whole, with
			// nothing applied and nothing acknowledged.
			if r.answer.Code() == obs.Timeout {
				return obs.E(obs.Timeout, "op timed out and SQLite rolled the transaction back", err)
			}
			// The same at the plan's file size cap (SQLITE_FULL). The
			// refusal keeps its sentence: how full the file is.
			if r.answer.Code() == obs.SizeCap {
				return obs.E(obs.SizeCap, "write refused at the size cap and SQLite rolled the transaction back", said(r.answer.Refusal.Why))
			}
			return obs.E(obs.Internal, "roll back refused op", err)
		}
	}
	if _, err := conn.ExecContext(ctx, `RELEASE op`); err != nil {
		return obs.E(obs.Internal, "release op savepoint", err)
	}
	r.counts, r.override, r.via = tx.counts, tx.override, tx.via()
	if !r.answer.Refused() && !req.Credential.Traceless() {
		r.marks = tx.pending()
	}
	r.unchanged = tx.unchanged && (!r.answer.Refused() || tx.quiet)
	if st := r.answer.Status; st != nil && !r.answer.Refused() {
		st.Override = tx.overrideLine()
	}
	if r.answer.Refused() {
		r.counts.RowsChanged = 0
	}
	if tx.became != "" && !r.answer.Refused() {
		p, err := store.PrincipalByID(ctx, conn, tx.became)
		if err != nil {
			return err
		}
		if r.caller, err = callerOf(ctx, conn, p); err != nil {
			return err
		}
	}
	return nil
}

func modeOf(req Request) string {
	if req.DryRun {
		return store.ModeDryRun
	}
	return store.ModeWrite
}

// said carries a refusal's sentence through an error, for a refusal that
// ends the whole write rather than being logged within it.
type said string

func (s said) Error() string { return "refusal" }
func (s said) Say() string   { return string(s) }
