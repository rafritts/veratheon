package workspace

import (
	"context"
	"testing"

	"github.com/rafritts/veratheon-tyrant/internal/grants"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/storage/memstore"
	"github.com/rafritts/veratheon-tyrant/internal/store"
)

// Decide answers the question without acting on it: a refused Decide sets
// up no refusal, and an allowed one by rank logs no override.
func TestDecideRecordsNothing(t *testing.T) {
	st := memstore.New()
	m := newMachine(t, st, Config{FlushAfter: 1 << 40})
	bot := m.redeem(t, "writer", store.KindBot, store.RankWorking, 0)
	chief := m.redeem(t, "chief", store.KindBot, store.RankChiefOfStaff, 0)

	got := m.svc.Do(context.Background(), req(bot, "look", "", "home/other/a"), Op{Run: func(ctx context.Context, tx *Tx) (answer.Answer, error) {
		d, err := tx.Decide(grants.Write, grants.Item("home/writer/a"))
		if err != nil || !d.Allowed || d.Via != "home folder" {
			t.Errorf("own home folder: %+v %v", d, err)
		}
		d, err = tx.Decide(grants.Read, grants.Item("home/other/a"))
		if err != nil || d.Allowed || d.Missing != "read on home/other/" {
			t.Errorf("another bot's home folder: %+v %v", d, err)
		}
		return answer.Answer{Body: "ok"}, nil
	}})
	wantCode(t, got, obs.OK)

	got = m.svc.Do(context.Background(), req(chief, "look", "", "home/writer/a"), Op{Run: func(ctx context.Context, tx *Tx) (answer.Answer, error) {
		d, err := tx.Decide(grants.Read, grants.Item("home/writer/a"))
		if err != nil || !d.Allowed || !d.Override {
			t.Errorf("rank: %+v %v", d, err)
		}
		return answer.Answer{Body: "ok"}, nil
	}})
	wantCode(t, got, obs.OK)
	m.svc.Close(context.Background())
	for _, r := range rowsFor(logRows(t, m), "look", "") {
		if r.Override {
			t.Fatalf("Decide must not log an override: %+v", r)
		}
	}
}
