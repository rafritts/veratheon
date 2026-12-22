package workspace

import (
	"context"
	"database/sql"
	"encoding/json"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
)

// entry is the v_log row for a call. Content never goes in it, except the
// answer itself when the call carried a request id, which the design keeps
// so that a retry is answered the same.
func (s *Service) entry(req Request, r result, mode string, start, now time.Time) store.LogEntry {
	code := r.answer.Code()
	e := store.LogEntry{
		ID:           store.NewID("log_"),
		At:           now,
		PrincipalID:  r.caller.ID,
		CallerKind:   string(r.caller.Kind),
		Rank:         obsRank(r.caller.Rank),
		Verb:         req.Verb,
		Op:           req.Op,
		Target:       req.Target,
		Mode:         mode,
		Outcome:      obs.Outcome(code),
		Code:         string(code),
		Duration:     req.Wait.Waited + time.Since(start), // a call that waited took the whole wait
		RowsChanged:  r.counts.RowsChanged,
		RowsReturned: r.counts.RowsReturned,
		Override:     r.override,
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
	// The answer to a redeemed code carries the new PAT, which must never be
	// stored; that call has no caller to replay to anyway.
	//
	// Only a change that was made is kept for replay. A refusal changed
	// nothing, so sending the call again is safe, and it must run again:
	// what refused it (a missing Grant, a full file) may since have been
	// put right.
	if mode == store.ModeWrite && req.RequestID != "" && !req.Credential.Redeeming && r.caller.Known() && !r.answer.Refused() {
		if b, err := json.Marshal(r.answer); err == nil {
			e.Answer, e.CallDigest = string(b), req.digest
		}
	}
	return e
}

// carry inserts this workspace's buffered read rows into the file being
// written, recording any human seen first on a read (the API let them in
// by their seat; the file does not count humans), and returns their ids
// so they can be dropped once the write is acknowledged.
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
