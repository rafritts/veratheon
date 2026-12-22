package workspace

import (
	"context"
	"database/sql"
	"testing"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/storage/memstore"
	"github.com/rafritts/veratheon-tyrant/internal/store"
)

// A refused step leaves nothing behind and carries the same refusal it
// would have on its own; the steps around it keep their changes.
func TestRunNestedRollsBackOnlyTheRefusedStep(t *testing.T) {
	m := newMachine(t, memstore.New(), Config{})
	bot := m.redeem(t, "worker", store.KindBot, store.RankWorking, 0)
	var refusal *answer.Refusal
	a := m.svc.Do(context.Background(), req(bot, "batch", "run", ""), Op{Mutates: true, Run: func(ctx context.Context, tx *Tx) (answer.Answer, error) {
		for _, path := range []string{"general/a", "secret/b", "general/c"} {
			op := writeNote(path, "x", nil)
			r, err := tx.RunNested(ctx, "note", "write", op.Run)
			if err != nil {
				return answer.Answer{}, err
			}
			if r.Refused() {
				refusal = r.Refusal
			}
		}
		return answer.Answer{Body: "ok"}, nil
	}})
	if a.Refused() {
		t.Fatal(a.Render())
	}
	if refusal == nil || refusal.Code != obs.NoWriteGrant || refusal.Missing != "write on secret/" || refusal.Fix == nil || refusal.Fix.Verb != "desk" {
		t.Fatalf("refusal %+v", refusal)
	}
	got := readNotes(t, m)
	if len(got) != 2 || got[0] != "general/a" || got[1] != "general/c" {
		t.Fatalf("notes %v", got)
	}
}

// A nested step that calls Unchanged or QuietRefusal must not cause the
// outer batch to roll back earlier steps that wrote data.
func TestRunNestedUnchangedStepDoesNotRollBackEarlierWrites(t *testing.T) {
	m := newMachine(t, memstore.New(), Config{})
	bot := m.redeem(t, "worker", store.KindBot, store.RankWorking, 0)
	a := m.svc.Do(context.Background(), req(bot, "batch", "run", "rq_nested_unchanged"), Op{Mutates: true, Run: func(ctx context.Context, tx *Tx) (answer.Answer, error) {
		if r, err := tx.RunNested(ctx, "note", "write", writeNote("general/kept", "hello", nil).Run); err != nil || r.Refused() {
			t.Fatalf("step 1: %v %+v", err, r)
		}
		if r, err := tx.RunNested(ctx, "queue", "take", func(_ context.Context, stx *Tx) (answer.Answer, error) {
			stx.Unchanged()
			return answer.Answer{Body: "nothing waiting"}, nil
		}); err != nil || r.Refused() {
			t.Fatalf("step 2: %v %+v", err, r)
		}
		if r, err := tx.RunNested(ctx, "queue", "take", func(_ context.Context, stx *Tx) (answer.Answer, error) {
			stx.QuietRefusal()
			return answer.Answer{Refusal: &answer.Refusal{Code: obs.Conflict, Why: "paused"}}, nil
		}); err != nil || !r.Refused() {
			t.Fatalf("step 3: %v %+v", err, r)
		}
		return answer.Answer{Body: "ok"}, nil
	}})
	if a.Refused() {
		t.Fatal(a.Render())
	}
	got := readNotes(t, m)
	if len(got) != 1 || got[0] != "general/kept" {
		t.Fatalf("earlier write was lost: notes = %v", got)
	}
}

func readNotes(t *testing.T, m machine) []string {
	t.Helper()
	var out []string
	_, err := m.mgr.Read(context.Background(), wsID, func(ctx context.Context, conn *sql.Conn) error {
		ns, err := store.NoteInfosUnder(ctx, conn, "")
		for _, n := range ns {
			out = append(out, n.Path)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}
