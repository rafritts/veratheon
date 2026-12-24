package workspace

import (
	"context"
	"database/sql"
	"time"

	"github.com/rafritts/veratheon/internal/mcp/answer"
	"github.com/rafritts/veratheon/internal/store"
)

func (s *Service) read(ctx context.Context, req Request, op Op, start time.Time) result {
	var r result
	unrecordedHuman := ""
	now := s.cfg.Now()

	stale, err := s.mgr.Read(ctx, req.WorkspaceID, func(ctx context.Context, conn *sql.Conn) error {
		caller, recorded, err := resolve(ctx, conn, req.Credential, now)
		if err != nil {
			return err
		}
		if !recorded && caller.Kind == store.KindHuman {
			unrecordedHuman = caller.ID
		}
		r.caller = caller
		if refused, err := standingRefusal(ctx, conn, op); err != nil {
			return err
		} else if refused != nil {
			r.answer = answer.Answer{Refusal: refused}
			return nil
		}
		tx := s.newTx(conn, req, caller, now, true)
		r.answer = runOp(ctx, req, op, tx, nil)
		if !r.answer.Refused() && !req.Wait.Check {
			tx.keepMarks()
		}
		r.counts, r.via = tx.counts, tx.via()
		return nil
	})
	if err != nil {
		return result{answer: failure(ctx, req, err)}
	}
	r.answer.Stale = stale
	if quietRun(req, r) || req.Wait.Check {
		return r
	}

	s.buf.add(req.WorkspaceID, pending{entry: s.entry(req, r, store.ModeRead, start, now), humanID: unrecordedHuman}, now)
	return r
}
