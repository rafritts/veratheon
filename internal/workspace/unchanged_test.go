package workspace

import (
	"context"
	"testing"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/storage/memstore"
	"github.com/rafritts/veratheon-tyrant/internal/store"
)

// A write that changed nothing (closing what is already closed) uploads
// nothing; its row waits like a read's, with no answer kept, so the same
// request id runs again rather than being answered from the log.
func TestAWriteThatChangedNothingUploadsNothing(t *testing.T) {
	st := memstore.New()
	m := newMachine(t, st, Config{})
	bot := m.redeem(t, "writer", store.KindBot, store.RankWorking, 0)
	puts := st.Count(memstore.OpPut)

	runs := 0
	op := Op{Mutates: true, Run: func(ctx context.Context, tx *Tx) (answer.Answer, error) {
		runs++
		// Anything the op did write before deciding is rolled back too.
		if _, err := store.InsertNote(ctx, tx.Conn, "general/stray", "", "x", tx.Caller.ID, tx.Now); err != nil {
			return answer.Answer{}, err
		}
		tx.Via("opener")
		tx.Unchanged()
		return answer.Answer{Status: &answer.Status{Did: "issue close: already closed"}}, nil
	}}
	r := req(bot, "issue", "close", "issues/1")
	r.RequestID = "close-1"
	if got := m.svc.Do(context.Background(), r, op); got.Refused() {
		t.Fatalf("%s", got.Render())
	}
	if st.Count(memstore.OpPut) != puts {
		t.Fatal("a write that changed nothing must upload nothing")
	}
	if hasNote(t, m, "general/stray") {
		t.Fatal("a write that changed nothing must leave the file as it was")
	}
	if got := m.svc.Do(context.Background(), r, op); got.Refused() || runs != 2 {
		t.Fatalf("the same request id must run again (runs %d): %s", runs, got.Render())
	}

	wantCode(t, m.svc.Do(context.Background(), req(bot, "note", "write", "general/b"), writeNote("general/b", "x", nil)), obs.OK)
	rows := rowsFor(logRows(t, m), "issue", "close")
	if len(rows) != 2 {
		t.Fatalf("want both rows carried in with the next write, got %d", len(rows))
	}
	for _, row := range rows {
		if row.Mode != store.ModeWrite || row.Outcome != "ok" || row.Answer != "" || row.Via != "opener" {
			t.Errorf("row: %+v", row)
		}
	}
}

// A refusal is never "unchanged": it is logged in its own write as before.
func TestARefusalIsNotUnchanged(t *testing.T) {
	st := memstore.New()
	m := newMachine(t, st, Config{})
	bot := m.redeem(t, "writer", store.KindBot, store.RankWorking, 0)
	puts := st.Count(memstore.OpPut)
	op := Op{Mutates: true, Run: func(ctx context.Context, tx *Tx) (answer.Answer, error) {
		tx.Unchanged()
		return answer.Answer{Refusal: &answer.Refusal{Code: obs.Conflict, Why: "no"}}, nil
	}}
	wantCode(t, m.svc.Do(context.Background(), req(bot, "issue", "change", "issues/1"), op), obs.Conflict)
	if st.Count(memstore.OpPut) == puts {
		t.Fatal("a refusal is uploaded with its log row")
	}
}

// A quiet refusal (a take from a paused queue, met again at every poll)
// uploads nothing: its row waits like a read's and reaches the trail with
// the next write, still a refusal.
func TestAQuietRefusalUploadsNothing(t *testing.T) {
	st := memstore.New()
	m := newMachine(t, st, Config{})
	bot := m.redeem(t, "taker", store.KindBot, store.RankWorking, 0)
	puts := st.Count(memstore.OpPut)
	op := Op{Mutates: true, Run: func(ctx context.Context, tx *Tx) (answer.Answer, error) {
		tx.QuietRefusal()
		return answer.Answer{Refusal: &answer.Refusal{Code: obs.QueuePaused, Why: "paused"}}, nil
	}}
	r := req(bot, "queue", "take", "queues/vetting/")
	r.RequestID = "take-1"
	wantCode(t, m.svc.Do(context.Background(), r, op), obs.QueuePaused)
	if st.Count(memstore.OpPut) != puts {
		t.Fatal("a quiet refusal must upload nothing")
	}
	wantCode(t, m.svc.Do(context.Background(), req(bot, "note", "write", "general/b"), writeNote("general/b", "x", nil)), obs.OK)
	rows := rowsFor(logRows(t, m), "queue", "take")
	if len(rows) != 1 || rows[0].Outcome != "refused" && rows[0].Outcome != "invalid" || rows[0].Answer != "" {
		t.Fatalf("want one refused row carried in with no answer kept, got %+v", rows)
	}
}
