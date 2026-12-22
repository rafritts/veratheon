package watch

import (
	"context"
	"database/sql"
	"sort"
	"strings"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
)

// tally is what the trail counts for a set of calls. Every figure is a
// column of v_log_daily too, counted the same way (store.FoldLog), so a
// tally over folded days is as exact as one over detail.
type tally struct {
	Calls, Reads, Writes, DryRuns           int64
	Refusals, Failures, Invalid, Retries    int64
	Overrides, RowsChanged, RowsReturned    int64
	AnswerBytes, DurationTotal, DurationMax int64
}

// tallyCols counts v_log rows into a tally, in tally's field order.
const tallyCols = `count(*), coalesce(sum(mode = 'read'), 0), coalesce(sum(mode = 'write'), 0), coalesce(sum(mode = 'dry_run'), 0),
	coalesce(sum(outcome = 'refused'), 0), coalesce(sum(outcome = 'failed'), 0), coalesce(sum(outcome = 'invalid'), 0), coalesce(sum(outcome = 'retry'), 0),
	coalesce(sum(override), 0), coalesce(sum(rows_changed), 0), coalesce(sum(rows_returned), 0),
	coalesce(sum(answer_bytes), 0), coalesce(sum(duration_ms), 0), coalesce(max(duration_ms), 0)`

// dailyCols sums v_log_daily rows into a tally, in the same order.
const dailyCols = `coalesce(sum(calls), 0), coalesce(sum(reads), 0), coalesce(sum(writes), 0), coalesce(sum(dry_runs), 0),
	coalesce(sum(refusals), 0), coalesce(sum(failures), 0), coalesce(sum(invalid), 0), coalesce(sum(retries), 0),
	coalesce(sum(overrides), 0), coalesce(sum(rows_changed), 0), coalesce(sum(rows_returned), 0),
	coalesce(sum(answer_bytes), 0), coalesce(sum(duration_ms_total), 0), coalesce(max(duration_ms_max), 0)`

func (t *tally) dest() []any {
	return []any{&t.Calls, &t.Reads, &t.Writes, &t.DryRuns, &t.Refusals, &t.Failures, &t.Invalid, &t.Retries,
		&t.Overrides, &t.RowsChanged, &t.RowsReturned, &t.AnswerBytes, &t.DurationTotal, &t.DurationMax}
}

func (t *tally) addUp(o tally) {
	t.Calls += o.Calls
	t.Reads += o.Reads
	t.Writes += o.Writes
	t.DryRuns += o.DryRuns
	t.Refusals += o.Refusals
	t.Failures += o.Failures
	t.Invalid += o.Invalid
	t.Retries += o.Retries
	t.Overrides += o.Overrides
	t.RowsChanged += o.RowsChanged
	t.RowsReturned += o.RowsReturned
	t.AnswerBytes += o.AnswerBytes
	t.DurationTotal += o.DurationTotal
	t.DurationMax = max(t.DurationMax, o.DurationMax)
}

// short is the one-line form: "230 calls: 180 reads, 40 writes, 10 refused,
// 2 overrides". Zero parts after calls are left out.
func (t tally) short() string {
	if t.Calls == 0 {
		return "no calls"
	}
	parts := []string{}
	add := func(n int64, s string) {
		if n > 0 {
			parts = append(parts, s)
		}
	}
	add(t.Reads, count(t.Reads, "read"))
	add(t.Writes, count(t.Writes, "write"))
	add(t.DryRuns, count(t.DryRuns, "dry run"))
	add(t.Refusals, num(t.Refusals)+" refused")
	add(t.Failures, num(t.Failures)+" failed")
	add(t.Overrides, count(t.Overrides, "override"))
	return count(t.Calls, "call") + ": " + strings.Join(parts, ", ")
}

// tallyOf counts the v_log rows c matches.
func tallyOf(ctx context.Context, conn *sql.Conn, c cond) (tally, error) {
	var t tally
	if err := conn.QueryRowContext(ctx, `SELECT `+tallyCols+` FROM v_log`+c.where(), c.args...).Scan(t.dest()...); err != nil {
		return t, obs.E(obs.Internal, "count log rows", err)
	}
	return t, nil
}

// botTally is one principal's tally and its latest call in the window.
type botTally struct {
	ID   string
	Last time.Time
	tally
}

// tallyByBot counts the rows c matches per principal, busiest first.
func tallyByBot(ctx context.Context, conn *sql.Conn, c cond) ([]botTally, error) {
	rows, err := conn.QueryContext(ctx,
		`SELECT coalesce(principal_id, ''), max(at), `+tallyCols+` FROM v_log`+c.where()+` GROUP BY 1`, c.args...)
	if err != nil {
		return nil, obs.E(obs.Internal, "count log rows by bot", err)
	}
	defer rows.Close()
	var out []botTally
	for rows.Next() {
		var b botTally
		var last string
		if err := rows.Scan(append([]any{&b.ID, &last}, b.dest()...)...); err != nil {
			return nil, obs.E(obs.Internal, "read log counts", err)
		}
		if b.Last, err = store.ParseTime(last); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	if err := rows.Err(); err != nil {
		return nil, obs.E(obs.Internal, "count log rows by bot", err)
	}
	sortBusiest(out)
	return out, nil
}

func sortBusiest(bs []botTally) {
	sort.Slice(bs, func(i, j int) bool {
		if bs[i].Calls != bs[j].Calls {
			return bs[i].Calls > bs[j].Calls
		}
		return bs[i].ID < bs[j].ID
	})
}

// lastCalls is each principal's latest recorded call.
func lastCalls(ctx context.Context, conn *sql.Conn) (map[string]time.Time, error) {
	rows, err := conn.QueryContext(ctx, `SELECT principal_id, max(at) FROM v_log WHERE principal_id IS NOT NULL GROUP BY 1`)
	if err != nil {
		return nil, obs.E(obs.Internal, "find last calls", err)
	}
	defer rows.Close()
	out := map[string]time.Time{}
	for rows.Next() {
		var id, at string
		if err := rows.Scan(&id, &at); err != nil {
			return nil, obs.E(obs.Internal, "read last call", err)
		}
		t, err := store.ParseTime(at)
		if err != nil {
			return nil, err
		}
		out[id] = t
	}
	return out, rows.Err()
}

// readRowsNote is said wherever reads are counted near now: a read's row
// reaches the file with the next write or within a minute.
const readRowsNote = "reads reach the trail with the next write or within 60 seconds, so the latest minute of reads may not be counted yet"
