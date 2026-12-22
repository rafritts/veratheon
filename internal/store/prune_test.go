package store

import (
	"context"
	"testing"
	"time"
)

func TestFoldLogPrunesRecordHistoryOnceADay(t *testing.T) {
	conn := open(t)
	ctx := context.Background()
	if _, err := Prepare(ctx, conn, false); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 11, 26, 9, 0, 0, 0, time.UTC)
	old, recent := now.Add(-HistoryKept-time.Hour), now.Add(-time.Hour)
	for _, at := range []time.Time{old, recent} {
		id, err := InsertSQLWrite(ctx, conn, SQLWrite{PrincipalID: "p", RequestID: "r", At: at, Statement: "x"})
		if err != nil {
			t.Fatal(err)
		}
		if err := InsertRowChanges(ctx, conn, []RowChange{{Table: "t", Op: "insert", Key: `{"id":1}`, New: "{}", At: at, ChangeID: id}}); err != nil {
			t.Fatal(err)
		}
		if err := InsertExport(ctx, conn, Export{At: at, Statement: "s", Format: "csv", BlobKey: "k"}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := SpendConfirmation(ctx, conn, "h", "p", now.Add(-48*time.Hour), time.Hour*1000); err != nil {
		t.Fatal(err)
	}
	if _, err := FoldLog(ctx, conn, now, 24*time.Hour); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{`SELECT count(*) FROM v_row_changes`, `SELECT count(*) FROM v_sql_writes`, `SELECT count(*) FROM v_exports`} {
		if n := count(t, conn, q); n != 1 {
			t.Errorf("%s: %d left, want 1", q, n)
		}
	}
	if n := count(t, conn, `SELECT count(*) FROM v_confirmations`); n != 0 {
		t.Errorf("%d spent codes left", n)
	}
}
