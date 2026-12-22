package store

import (
	"context"
	"database/sql"
	"strings"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

// LogFilter narrows the audit trail. Zero fields match everything.
type LogFilter struct {
	PrincipalID  string
	Verb         string
	Outcome      string // ok, refused, invalid, retry, failed
	TargetPrefix string
	Since, Until time.Time
	// RefusedOrOverride keeps only refused calls and calls a bot was
	// allowed by rank alone: what a human looking for trouble wants first.
	// The human's own calls are above Grants and never count as overrides.
	RefusedOrOverride bool
	Offset, Limit     int
}

// LogPage returns the rows f matches, newest first, from f.Offset, at most
// f.Limit, and how many match in all.
func LogPage(ctx context.Context, conn *sql.Conn, f LogFilter) ([]LogEntry, int, error) {
	var where []string
	var args []any
	add := func(clause string, v any) {
		where = append(where, clause)
		args = append(args, v)
	}
	if f.PrincipalID != "" {
		add(`principal_id = ?`, f.PrincipalID)
	}
	if f.Verb != "" {
		add(`verb = ?`, f.Verb)
	}
	if f.Outcome != "" {
		add(`outcome = ?`, f.Outcome)
	}
	if f.TargetPrefix != "" {
		add(`substr(target, 1, length(?)) = ?`, f.TargetPrefix)
		args = append(args, f.TargetPrefix)
	}
	if !f.Since.IsZero() {
		add(`at >= ?`, FormatTime(f.Since))
	}
	if !f.Until.IsZero() {
		add(`at < ?`, FormatTime(f.Until))
	}
	if f.RefusedOrOverride {
		where = append(where, `(outcome <> 'ok' OR (override = 1 AND caller_kind <> 'human'))`)
	}
	cond := ""
	if len(where) > 0 {
		cond = ` WHERE ` + strings.Join(where, ` AND `)
	}
	var total int
	if err := conn.QueryRowContext(ctx, `SELECT count(*) FROM v_log`+cond, args...).Scan(&total); err != nil {
		return nil, 0, obs.E(obs.Internal, "count log rows", err)
	}
	rows, err := conn.QueryContext(ctx,
		`SELECT id, at, coalesce(principal_id, ''), caller_kind, rank, verb, op, target, mode, outcome, code,
		        duration_ms, rows_changed, rows_returned, override, coalesce(request_id, ''), why, missing
		 FROM v_log`+cond+` ORDER BY at DESC, rowid DESC LIMIT ? OFFSET ?`, append(args, f.Limit, f.Offset)...)
	if err != nil {
		return nil, 0, obs.E(obs.Internal, "page log rows", err)
	}
	defer rows.Close()
	var out []LogEntry
	for rows.Next() {
		var e LogEntry
		var at string
		var ms int64
		var override int
		if err := rows.Scan(&e.ID, &at, &e.PrincipalID, &e.CallerKind, &e.Rank, &e.Verb, &e.Op, &e.Target,
			&e.Mode, &e.Outcome, &e.Code, &ms, &e.RowsChanged, &e.RowsReturned, &override,
			&e.RequestID, &e.Why, &e.Missing); err != nil {
			return nil, 0, obs.E(obs.Internal, "read log row", err)
		}
		if e.At, err = ParseTime(at); err != nil {
			return nil, 0, err
		}
		e.Duration, e.Override = time.Duration(ms)*time.Millisecond, override == 1
		out = append(out, e)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, obs.E(obs.Internal, "page log rows", err)
	}
	return out, total, nil
}
