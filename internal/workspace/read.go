package workspace

import (
	"context"
	"database/sql"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
)

// read runs an op on a read-only connection. Its log row, refused or not,
// is buffered and written with the workspace's next write or the timed
// flush: a read never waits on an upload. A traceless caller's reads write
// nothing at all (Credential.Traceless).
func (s *Service) read(ctx context.Context, req Request, op Op, start time.Time) result {
	var r result
	var credErr error
	unrecordedHuman := ""
	now := s.cfg.Now()

	stale, err := s.mgr.Read(ctx, req.WorkspaceID, func(ctx context.Context, conn *sql.Conn) error {
		caller, recorded, err := resolve(ctx, conn, req.WorkspaceID, req.Credential, now)
		if err != nil {
			if isCredentialRefusal(err) {
				credErr = err
				return nil
			}
			return err
		}
		if !recorded && req.Credential.HumanID != "" {
			// A human first seen on a read is recorded with the next write
			// (carry). The cap on humans is not the file's to count: the API
			// let them in by their seat in the organization.
			unrecordedHuman = caller.ID
		}
		r.caller = caller
		if req.Credential.Visitor {
			if open, err := store.Public(ctx, conn); err != nil {
				return err
			} else if !open {
				// Supabase says public and the file does not: a visibility
				// change whose file write did not land. Visitors are served
				// only when both agree, answered as for no workspace at all.
				r.answer = refusal(obs.E(obs.WorkspaceNotFound, "visitor met a file that is not public", nil))
				return nil
			}
		}
		if refused, err := standingRefusal(ctx, conn, op); err != nil {
			return err
		} else if refused != nil {
			r.answer = answer.Answer{Refusal: refused}
			return nil
		}
		tx := s.newTx(ctx, conn, req, caller, now, true)
		r.answer = runOp(ctx, req, op, tx, nil)
		if !r.answer.Refused() && !req.Credential.Traceless() && !req.Wait.Check {
			tx.keepMarks()
		}
		r.counts, r.override, r.via = tx.counts, tx.override, tx.via()
		return nil
	})
	if err != nil {
		// No file, or none could be had: there is nowhere to log it.
		return result{answer: failure(ctx, req, err)}
	}
	if credErr != nil {
		r = result{answer: refusal(credErr)}
	}
	r.answer.Stale = stale
	if req.Credential.Traceless() || quietRun(req, r) || req.Wait.Check {
		// The developer, support and visitors leave no row in the
		// customer's file, refused or not: their trail is the call line and
		// the operational event. A run a door will repeat leaves its row
		// to the last run (Wait.More), and a door's check between runs
		// leaves none, even refused: the door then makes an ordinary run,
		// whose refusal is logged (Wait.Check).
		return r
	}

	s.buf.add(req.WorkspaceID, pending{entry: s.entry(req, r, store.ModeRead, start, now), humanID: unrecordedHuman}, now)
	return r
}
