package store

import (
	"context"
	"testing"
	"time"
)

func TestFoldLogKeepsEveryTotalAndRunsOnceADay(t *testing.T) {
	ctx := context.Background()
	conn := open(t)
	if _, err := Prepare(ctx, conn, false); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 11, 26, 9, 0, 0, 0, time.UTC)
	old := now.Add(-100 * 24 * time.Hour)
	rows := []LogEntry{
		{At: old, PrincipalID: "p_a", Verb: "note", Op: "read", Mode: ModeRead, Outcome: "ok", Code: "ok", Duration: 5 * time.Millisecond, RowsReturned: 3, AnswerBytes: 100},
		{At: old.Add(time.Hour), PrincipalID: "p_a", Verb: "note", Op: "write", Mode: ModeWrite, Outcome: "refused", Code: "no_write_grant", Duration: 9 * time.Millisecond, AnswerBytes: 40},
		{At: old.Add(2 * time.Hour), PrincipalID: "p_a", Verb: "note", Op: "write", Mode: ModeWrite, Outcome: "ok", Code: "ok", Override: true, RowsChanged: 2, AnswerBytes: 60, RequestID: "r1", Answer: "{}"},
		{At: old, Verb: "enter", Mode: ModeRead, Outcome: "refused", Code: "bad_credential"},
		{At: now.Add(-2 * 24 * time.Hour), PrincipalID: "p_a", Verb: "note", Op: "write", Mode: ModeWrite, Outcome: "ok", Code: "ok", RequestID: "r2", Answer: "{}"},
		{At: now.Add(-time.Hour), PrincipalID: "p_a", Verb: "note", Op: "write", Mode: ModeWrite, Outcome: "ok", Code: "ok", RequestID: "r3", Answer: "{}"},
	}
	for _, e := range rows {
		e.ID = NewID("log_")
		if err := InsertLog(ctx, conn, e); err != nil {
			t.Fatal(err)
		}
	}
	n, err := FoldLog(ctx, conn, now, 24*time.Hour)
	if err != nil || n != 4 {
		t.Fatalf("folded %d rows, err %v; want 4", n, err)
	}
	day := old.Format("2006-01-02")
	var calls, reads, writes, refusals, overrides, changed, returned, bytes, total, longest int
	err = conn.QueryRowContext(ctx, `SELECT calls, reads, writes, refusals, overrides, rows_changed, rows_returned, answer_bytes,
		duration_ms_total, duration_ms_max FROM v_log_daily WHERE day = ? AND principal_id = 'p_a'`, day).
		Scan(&calls, &reads, &writes, &refusals, &overrides, &changed, &returned, &bytes, &total, &longest)
	if err != nil {
		t.Fatal(err)
	}
	if calls != 3 || reads != 1 || writes != 2 || refusals != 1 || overrides != 1 || changed != 2 || returned != 3 || bytes != 200 || total != 14 || longest != 9 {
		t.Fatalf("daily totals wrong: %d %d %d %d %d %d %d %d %d %d", calls, reads, writes, refusals, overrides, changed, returned, bytes, total, longest)
	}
	if got := count(t, conn, `SELECT calls FROM v_log_daily WHERE principal_id = ''`); got != 1 {
		t.Fatalf("calls with no caller fold under '': %d", got)
	}
	if got := count(t, conn, `SELECT count(*) FROM v_log`); got != 2 {
		t.Fatalf("recent rows must stay: %d", got)
	}
	if got := count(t, conn, `SELECT count(*) FROM v_log WHERE answer IS NOT NULL`); got != 1 {
		t.Fatalf("only the answer inside the replay window stays: %d", got)
	}

	// A late row for a folded day is folded again the next day, adding to
	// the totals; the same day it is left alone.
	late := LogEntry{ID: NewID("log_"), At: old, PrincipalID: "p_a", Verb: "note", Mode: ModeRead, Outcome: "ok", Code: "ok"}
	if err := InsertLog(ctx, conn, late); err != nil {
		t.Fatal(err)
	}
	if n, _ := FoldLog(ctx, conn, now.Add(time.Hour), 24*time.Hour); n != 0 {
		t.Fatalf("a second fold the same day must do nothing, folded %d", n)
	}
	if n, _ := FoldLog(ctx, conn, now.Add(24*time.Hour), 24*time.Hour); n != 1 {
		t.Fatalf("the next day folds the late row, folded %d", n)
	}
	if got := count(t, conn, `SELECT calls FROM v_log_daily WHERE day = ? AND principal_id = 'p_a'`, day); got != 4 {
		t.Fatalf("late row adds to its day: %d", got)
	}
}

func TestLogDetailFromIsAMidnight(t *testing.T) {
	got := LogDetailFrom(time.Date(2026, 11, 26, 17, 3, 0, 0, time.UTC))
	if want := time.Date(2026, 8, 28, 0, 0, 0, 0, time.UTC); !got.Equal(want) {
		t.Fatalf("got %s, want %s", got, want)
	}
}
