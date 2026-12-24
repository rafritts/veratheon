package store

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/rafritts/veratheon/internal/obs"
)

// LogEntry is one row of v_log. It never holds note bodies or row values;
// Answer, kept only when the call had a request id, is the one exception,
// so a retry gets the same answer.
type LogEntry struct {
	ID           string
	At           time.Time
	PrincipalID  string
	CallerKind   string
	Verb, Op     string
	Target       string
	Mode         string // read, write, dry_run
	Outcome      string // ok, refused, invalid, retry, failed
	Code         string
	Duration     time.Duration
	RowsChanged  int64
	RowsReturned int64
	Via          string
	RequestID    string
	Why          string
	Missing      string // the broken Rule or condition
	Answer       string // JSON; "" unless RequestID is set
	CallDigest   string
	AnswerBytes  int
}

// Log modes.
const (
	ModeRead   = "read"
	ModeWrite  = "write"
	ModeDryRun = "dry_run"
)

// InsertLog adds a row. Inserting a row whose id is already there does
// nothing: a buffered read row may be carried by more than one write.
func InsertLog(ctx context.Context, conn *sql.Conn, e LogEntry) error {
	_, err := conn.ExecContext(ctx,
		`INSERT INTO v_log (id, at, principal_id, caller_kind, verb, op, target, mode, outcome, code,
		                    duration_ms, rows_changed, rows_returned, request_id, why, missing, answer, answer_bytes, via, call_digest)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT (id) DO NOTHING`,
		e.ID, FormatTime(e.At), nullString(e.PrincipalID), e.CallerKind, e.Verb, e.Op, e.Target,
		e.Mode, e.Outcome, e.Code, e.Duration.Milliseconds(), e.RowsChanged, e.RowsReturned,
		nullString(e.RequestID), e.Why, e.Missing, nullString(e.Answer), e.AnswerBytes, e.Via, nullString(e.CallDigest))
	if err != nil {
		return obs.E(obs.Internal, "insert log row", err)
	}
	return nil
}

// Stored is an answer kept for replay, with the call it answered.
type Stored struct {
	Answer     string // JSON
	CallDigest string
	Verb, Op   string
	At         time.Time
}

// StoredAnswer finds the answer this principal was given for requestID at
// or after since. ok is false when there is none.
func StoredAnswer(ctx context.Context, conn *sql.Conn, principalID, requestID string, since time.Time) (s Stored, ok bool, err error) {
	var at string
	err = conn.QueryRowContext(ctx,
		`SELECT answer, coalesce(call_digest, ''), verb, op, at FROM v_log
		 WHERE principal_id = ? AND request_id = ? AND answer IS NOT NULL AND at >= ?
		 ORDER BY at DESC LIMIT 1`, principalID, requestID, FormatTime(since)).Scan(&s.Answer, &s.CallDigest, &s.Verb, &s.Op, &at)
	if errors.Is(err, sql.ErrNoRows) {
		return Stored{}, false, nil
	}
	if err != nil {
		return Stored{}, false, obs.E(obs.Internal, "look up stored answer", err)
	}
	if s.At, err = ParseTime(at); err != nil {
		return Stored{}, false, err
	}
	return s, true, nil
}

// LogRows returns the newest rows first, up to limit.
func LogRows(ctx context.Context, conn *sql.Conn, limit int) ([]LogEntry, error) {
	rows, err := conn.QueryContext(ctx,
		`SELECT id, at, coalesce(principal_id, ''), caller_kind, verb, op, target, mode, outcome, code,
		        duration_ms, rows_changed, rows_returned, coalesce(request_id, ''), why, missing, coalesce(answer, ''), via
		 FROM v_log ORDER BY at DESC, rowid DESC LIMIT ?`, limit)
	if err != nil {
		return nil, obs.E(obs.Internal, "list log rows", err)
	}
	defer rows.Close()
	var out []LogEntry
	for rows.Next() {
		var e LogEntry
		var at string
		var ms int64
		if err := rows.Scan(&e.ID, &at, &e.PrincipalID, &e.CallerKind, &e.Verb, &e.Op, &e.Target,
			&e.Mode, &e.Outcome, &e.Code, &ms, &e.RowsChanged, &e.RowsReturned,
			&e.RequestID, &e.Why, &e.Missing, &e.Answer, &e.Via); err != nil {
			return nil, obs.E(obs.Internal, "read log row", err)
		}
		if e.At, err = ParseTime(at); err != nil {
			return nil, err
		}
		e.Duration = time.Duration(ms) * time.Millisecond
		out = append(out, e)
	}
	if err := rows.Err(); err != nil {
		return nil, obs.E(obs.Internal, "list log rows", err)
	}
	return out, nil
}

// LastCallBefore returns the time of the principal's latest logged call
// before the given time.
func LastCallBefore(ctx context.Context, conn *sql.Conn, principalID string, before time.Time) (time.Time, bool, error) {
	var at string
	err := conn.QueryRowContext(ctx,
		`SELECT at FROM v_log WHERE principal_id = ? AND at < ? ORDER BY at DESC LIMIT 1`,
		principalID, FormatTime(before)).Scan(&at)
	if errors.Is(err, sql.ErrNoRows) {
		return time.Time{}, false, nil
	}
	if err != nil {
		return time.Time{}, false, obs.E(obs.Internal, "find last call", err)
	}
	t, err := ParseTime(at)
	return t, err == nil, err
}
