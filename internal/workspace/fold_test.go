package workspace

import (
	"context"
	"database/sql"
	"sync"
	"testing"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/storage/memstore"
	"github.com/rafritts/veratheon-tyrant/internal/store"
)

// The trail is folded by the first write of a day, in that write's
// transaction, and each row records the size of its answer.
func TestTheFirstWriteOfADayFoldsTheLog(t *testing.T) {
	var mu sync.Mutex
	now := time.Date(2026, 11, 26, 9, 0, 0, 0, time.UTC)
	clock := func() time.Time { mu.Lock(); defer mu.Unlock(); return now }
	m := newMachine(t, memstore.New(), Config{Now: clock})
	bot := m.redeem(t, "writer", store.KindBot, store.RankWorking, 0)

	if err := m.mgr.Write(context.Background(), wsID, func(ctx context.Context, conn *sql.Conn) error {
		return store.InsertLog(ctx, conn, store.LogEntry{ID: "log_old", At: now.Add(-120 * 24 * time.Hour),
			PrincipalID: "p_x", Verb: "note", Op: "read", Mode: store.ModeRead, Outcome: "ok", Code: "ok"})
	}); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	now = now.Add(24 * time.Hour) // redeem folded today already; tomorrow's first write folds again
	mu.Unlock()
	wantCode(t, m.svc.Do(context.Background(), req(bot, "note", "write", "general/a"), writeNote("general/a", "x", nil)), obs.OK)

	rows := logRows(t, m)
	for _, r := range rows {
		if r.ID == "log_old" {
			t.Fatal("a row older than 90 days must be folded and removed")
		}
	}
	daily := inFile(t, m, func(ctx context.Context, conn *sql.Conn) (int, error) {
		var n int
		err := conn.QueryRowContext(ctx, `SELECT calls FROM v_log_daily WHERE principal_id = 'p_x'`).Scan(&n)
		return n, err
	})
	if daily != 1 {
		t.Fatalf("the folded row must be counted in v_log_daily, got %d", daily)
	}
	sized := inFile(t, m, func(ctx context.Context, conn *sql.Conn) (int, error) {
		var n int
		err := conn.QueryRowContext(ctx, `SELECT answer_bytes FROM v_log WHERE target = 'general/a'`).Scan(&n)
		return n, err
	})
	if sized == 0 {
		t.Fatal("the row must record the size of its answer")
	}
}
