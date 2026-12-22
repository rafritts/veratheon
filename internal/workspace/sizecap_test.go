package workspace

import (
	"context"
	"testing"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/storage/memstore"
	"github.com/rafritts/veratheon-tyrant/internal/store"
)

// A write refused at the file's size cap can be rolled back whole by
// SQLite (it does so when SQLITE_FULL meets a spilled cache), and the
// call's own log row with it. The row then goes through the read-log
// buffer and reaches v_log with the next write, without a stored answer,
// so a retry once there is room runs. The op stands in for SQLite by
// ending the transaction itself, which is what SQLite does in that case.
func TestARefusalAtTheSizeCapIsStillLogged(t *testing.T) {
	st := memstore.New()
	m := newMachine(t, st, Config{})
	bot := m.redeem(t, "writer", store.KindBot, store.RankWorking, 0)
	full := Op{Mutates: true, Run: func(ctx context.Context, tx *Tx) (answer.Answer, error) {
		if _, err := store.InsertNote(ctx, tx.Conn, "general/half", "", "x", tx.Caller.ID, tx.Now); err != nil {
			return answer.Answer{}, err
		}
		if _, err := tx.Conn.ExecContext(ctx, `ROLLBACK`); err != nil {
			return answer.Answer{}, err
		}
		return answer.Answer{}, obs.E(obs.SizeCap, "workspace file at its size cap", nil)
	}}
	r := req(bot, "record", "sql", "general_big")
	r.RequestID = "big"
	wantCode(t, m.svc.Do(context.Background(), r, full), obs.SizeCap)
	if rows := rowsFor(logRows(t, m), "record", "sql"); len(rows) != 0 {
		t.Fatalf("logged in a transaction SQLite rolled back: %+v", rows)
	}

	small := Op{Mutates: true, Run: func(ctx context.Context, tx *Tx) (answer.Answer, error) {
		_, err := store.InsertNote(ctx, tx.Conn, "general/after", "", "x", tx.Caller.ID, tx.Now)
		return answer.Answer{Body: "ok"}, err
	}}
	wantCode(t, m.svc.Do(context.Background(), req(bot, "note", "write", "general/after"), small), obs.OK)
	rows := rowsFor(logRows(t, m), "record", "sql")
	if len(rows) != 1 || rows[0].Code != string(obs.SizeCap) || rows[0].Answer != "" || rows[0].RequestID != "big" {
		t.Fatalf("the refusal at the cap is not in v_log as it should be: %+v", rows)
	}
	if hasNote(t, m, "general/half") {
		t.Fatal("the refused write left a note behind")
	}
}
