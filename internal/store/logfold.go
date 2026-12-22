package store

import (
	"context"
	"database/sql"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

// LogKept is how long v_log keeps each call in detail. Older rows are
// folded into v_log_daily and removed (VERATHEON_APP.md, "What watch
// shows").
const LogKept = 90 * 24 * time.Hour

// MetaLogFolded is the v_meta key holding the UTC day the log was last
// folded, so a workspace folds at most once a day.
const MetaLogFolded = "log.folded_on"

// LogDetailFrom is the first moment v_log still holds in detail at now:
// midnight UTC, LogKept before today. Rows before it are folded whole days
// at a time, so a day is either all detail or all totals.
func LogDetailFrom(now time.Time) time.Time {
	d := now.UTC().Add(-LogKept)
	return time.Date(d.Year(), d.Month(), d.Day(), 0, 0, 0, 0, time.UTC)
}

// foldSelect is what a folded day keeps, each figure computed from v_log rows
// exactly as watch op=stats counts them.
const foldSelect = `SELECT substr(at, 1, 10), coalesce(principal_id, ''),
	count(*), sum(mode = 'read'), sum(mode = 'write'), sum(mode = 'dry_run'),
	sum(outcome = 'refused'), sum(outcome = 'failed'), sum(outcome = 'invalid'), sum(outcome = 'retry'),
	sum(override), sum(rows_changed), sum(rows_returned), sum(answer_bytes), sum(duration_ms), max(duration_ms)
	FROM v_log WHERE at < ? GROUP BY 1, 2`

// HistoryKept is how long row history, the statement text of changes,
// exports and spent confirmation codes are kept (VERATHEON_APP.md "History
// of data": 90 days). Changes of shape are kept for good: a dropped table
// is found through them.
const HistoryKept = 90 * 24 * time.Hour

// PruneHistory removes row history, change statements and exports older
// than HistoryKept, and spent confirmation codes older than a day, which
// have long lapsed. FoldLog runs it once a day.
func PruneHistory(ctx context.Context, conn *sql.Conn, now time.Time) error {
	cut := FormatTime(now.Add(-HistoryKept))
	for _, q := range []struct{ sql, at string }{
		{`DELETE FROM v_row_changes WHERE at < ?`, cut},
		{`DELETE FROM v_sql_writes WHERE at < ?`, cut},
		{`DELETE FROM v_exports WHERE at < ?`, cut},
		{`DELETE FROM v_confirmations WHERE used_at < ?`, FormatTime(now.Add(-24 * time.Hour))},
	} {
		if _, err := conn.ExecContext(ctx, q.sql, q.at); err != nil {
			return obs.E(obs.Internal, "prune record history", err)
		}
	}
	return nil
}

// FoldLog runs the trail's retention once per UTC day: rows from before
// LogDetailFrom are added to v_log_daily and removed, and answers kept for
// request-id replay are dropped once older than replay; record history is
// pruned (PruneHistory). It runs inside a
// write, so it travels with that write's upload and is redone with it.
// folded is the number of rows removed; 0 when it already ran today.
func FoldLog(ctx context.Context, conn *sql.Conn, now time.Time, replay time.Duration) (folded int64, err error) {
	today := now.UTC().Format("2006-01-02")
	if last, ok, err := MetaGet(ctx, conn, MetaLogFolded); err != nil || (ok && last == today) {
		return 0, err
	}
	cut := FormatTime(LogDetailFrom(now))
	_, err = conn.ExecContext(ctx,
		`INSERT INTO v_log_daily (day, principal_id, calls, reads, writes, dry_runs, refusals, failures, invalid, retries,
		                          overrides, rows_changed, rows_returned, answer_bytes, duration_ms_total, duration_ms_max) `+foldSelect+`
		 ON CONFLICT (day, principal_id) DO UPDATE SET
		   calls = calls + excluded.calls, reads = reads + excluded.reads, writes = writes + excluded.writes,
		   dry_runs = dry_runs + excluded.dry_runs, refusals = refusals + excluded.refusals,
		   failures = failures + excluded.failures, invalid = invalid + excluded.invalid, retries = retries + excluded.retries,
		   overrides = overrides + excluded.overrides, rows_changed = rows_changed + excluded.rows_changed,
		   rows_returned = rows_returned + excluded.rows_returned, answer_bytes = answer_bytes + excluded.answer_bytes,
		   duration_ms_total = duration_ms_total + excluded.duration_ms_total,
		   duration_ms_max = max(duration_ms_max, excluded.duration_ms_max)`, cut)
	if err != nil {
		return 0, obs.E(obs.Internal, "fold log rows into daily totals", err)
	}
	res, err := conn.ExecContext(ctx, `DELETE FROM v_log WHERE at < ?`, cut)
	if err != nil {
		return 0, obs.E(obs.Internal, "remove folded log rows", err)
	}
	folded, _ = res.RowsAffected()
	if _, err := conn.ExecContext(ctx, `UPDATE v_log SET answer = NULL, call_digest = NULL WHERE answer IS NOT NULL AND at < ?`,
		FormatTime(now.Add(-replay))); err != nil {
		return 0, obs.E(obs.Internal, "drop stored replay answers", err)
	}
	if err := PruneHistory(ctx, conn, now); err != nil {
		return 0, err
	}
	if err := MetaSet(ctx, conn, MetaLogFolded, today); err != nil {
		return 0, err
	}
	return folded, nil
}
