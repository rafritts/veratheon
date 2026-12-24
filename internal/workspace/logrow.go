package workspace

import (
	"context"
	"database/sql"
	"encoding/json"
	"time"

	"github.com/rafritts/veratheon/internal/obs"
	"github.com/rafritts/veratheon/internal/store"
)

func (s *Service) entry(req Request, r result, mode string, start, now time.Time) store.LogEntry {
	code := r.answer.Code()
	e := store.LogEntry{
		ID:           store.NewID("log_"),
		At:           now,
		PrincipalID:  r.caller.ID,
		CallerKind:   string(r.caller.Kind),
		Verb:         req.Verb,
		Op:           req.Op,
		Target:       req.Target,
		Mode:         mode,
		Outcome:      obs.Outcome(code),
		Code:         string(code),
		Duration:     req.Wait.Waited + time.Since(start),
		RowsChanged:  r.counts.RowsChanged,
		RowsReturned: r.counts.RowsReturned,
		Via:          r.via,
		RequestID:    req.RequestID,
		Why:          req.Why,
		AnswerBytes:  len(r.answer.Render()),
	}
	if ref := r.answer.Refusal; ref != nil {
		e.Missing = ref.Missing
		if e.Missing == "" && ref.Code == obs.RuleBroken {
			e.Missing = ref.Why
		}
	}
	if mode == store.ModeWrite && req.RequestID != "" && r.caller.Known() && !r.answer.Refused() {
		if b, err := json.Marshal(r.answer); err == nil {
			e.Answer, e.CallDigest = string(b), req.digest
		}
	}
	return e
}

func (s *Service) carry(ctx context.Context, conn *sql.Conn, workspaceID string) ([]string, error) {
	rows := s.buf.snapshot(workspaceID)
	ids := make([]string, 0, len(rows))
	for _, p := range rows {
		if p.humanID != "" {
			if _, err := store.EnsureHuman(ctx, conn, p.humanID, p.entry.At); err != nil {
				return nil, err
			}
		}
		if err := store.InsertLog(ctx, conn, p.entry); err != nil {
			return nil, err
		}
		ids = append(ids, p.entry.ID)
	}
	return ids, nil
}
