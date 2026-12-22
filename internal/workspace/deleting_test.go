package workspace

import (
	"context"
	"testing"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/storage/memstore"
	"github.com/rafritts/veratheon-tyrant/internal/store"
)

// A deletion requested through one machine stops every machine's writes and
// reads at once, from the file's own mark, with no account gate in front
// (the gate's answer can be minutes old on another machine): hosted, a bot
// wrote through the other machine for about five minutes.
func TestDeletionInTheFileStopsEveryMachine(t *testing.T) {
	st := memstore.New()
	a, b := newMachine(t, st, Config{}), newMachine(t, st, Config{})
	bot := a.redeem(t, "writer", store.KindBot, store.RankWorking, 0)
	wantCode(t, b.svc.Do(context.Background(), req(bot, "note", "write", "general/a"), writeNote("general/a", "before", nil)), obs.OK)

	requested := Op{Mutates: true, WhileDeleting: true, WhileArchived: true, Run: func(ctx context.Context, tx *Tx) (answer.Answer, error) {
		return answer.Answer{Body: "deletion requested"}, store.SetWorkspaceSetting(ctx, tx.Conn, store.SettingDeletion, store.FormatTime(tx.Now))
	}}
	wantCode(t, a.svc.Do(context.Background(), req(bot, "library", "workspace", ""), requested), obs.OK)

	for name, m := range map[string]machine{"the machine that took it": a, "the other machine": b} {
		runs := 0
		w := m.svc.Do(context.Background(), req(bot, "note", "write", "general/b"), writeNote("general/b", "after", &runs))
		wantCode(t, w, obs.WorkspaceDeleting)
		if runs != 0 {
			t.Fatalf("%s: the op ran %d times while deletion was requested", name, runs)
		}
		if !contains(w.Render(), "deleted for good at") {
			t.Fatalf("%s: the refusal says when it is deleted for good:\n%s", name, w.Render())
		}
		wantCode(t, m.svc.Do(context.Background(), req(bot, "note", "read", "general/a"), readNote("general/a")), obs.WorkspaceDeleting)
		// What must work while deleting still does: the briefing, the
		// overview, the settings, cancelling.
		allowed := Op{WhileDeleting: true, Run: func(context.Context, *Tx) (answer.Answer, error) { return answer.Answer{Body: "ok"}, nil }}
		wantCode(t, m.svc.Do(context.Background(), req(bot, "enter", "briefing", ""), allowed), obs.OK)
	}
	if hasNote(t, a, "general/b") {
		t.Fatal("a write after the request reached the file")
	}
	refused := 0
	for _, r := range rowsFor(logRows(t, a), "note", "write") {
		if r.Code == string(obs.WorkspaceDeleting) {
			refused++
		}
	}
	if refused != 2 {
		t.Fatalf("each refused write is logged as refused: %d", refused)
	}

	cancelled := Op{Mutates: true, WhileDeleting: true, WhileArchived: true, Run: func(ctx context.Context, tx *Tx) (answer.Answer, error) {
		return answer.Answer{Body: "deletion cancelled"}, store.SetWorkspaceSetting(ctx, tx.Conn, store.SettingDeletion, "")
	}}
	wantCode(t, b.svc.Do(context.Background(), req(bot, "library", "workspace", ""), cancelled), obs.OK)
	wantCode(t, a.svc.Do(context.Background(), req(bot, "note", "write", "general/b"), writeNote("general/b", "after", nil)), obs.OK)
}
