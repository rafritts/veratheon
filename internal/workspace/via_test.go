package workspace

import (
	"context"
	"strings"
	"testing"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/storage/memstore"
	"github.com/rafritts/veratheon-tyrant/internal/store"
)

// The trail keeps what allowed each call: a Grant by id, a home folder,
// rank for the Chief of Staff acting where nothing else allows it (an
// override), the human for the human (never an override).
func TestTheTrailKeepsWhatAllowedACall(t *testing.T) {
	m := newMachine(t, memstore.New(), Config{})
	bot := m.redeem(t, "writer", store.KindBot, store.RankWorking, 0)
	cos := m.redeem(t, "chief", store.KindBot, store.RankChiefOfStaff, 0)
	wantCode(t, m.svc.Do(context.Background(), req(bot, "note", "write", "general/a"), writeNote("general/a", "x", nil)), obs.OK)
	wantCode(t, m.svc.Do(context.Background(), req(bot, "note", "write", "home/writer/b"), writeNote("home/writer/b", "x", nil)), obs.OK)
	wantCode(t, m.svc.Do(context.Background(), req(cos, "note", "write", "home/writer/c"), writeNote("home/writer/c", "x", nil)), obs.OK)
	wantCode(t, m.svc.Do(context.Background(), req(Credential{HumanID: "u1"}, "note", "write", "home/writer/d"), writeNote("home/writer/d", "x", nil)), obs.OK)
	got := map[string]store.LogEntry{}
	for _, r := range rowsFor(logRows(t, m), "note", "write") {
		got[r.Target] = r
	}
	if r := got["general/a"]; !strings.HasPrefix(r.Via, "grant:") || r.Override {
		t.Errorf("a write through a Grant: %+v", r)
	}
	if r := got["home/writer/b"]; r.Via != "home folder" || r.Override {
		t.Errorf("a write in a home folder: %+v", r)
	}
	if r := got["home/writer/c"]; r.Via != "rank" || !r.Override {
		t.Errorf("the Chief of Staff by rank: %+v", r)
	}
	if r := got["home/writer/d"]; r.Via != "human" || r.Override {
		t.Errorf("the human: %+v", r)
	}
}

// Via records standing no Grant decided, beside the Grants that did.
func TestViaRecordsStandingBesideGrants(t *testing.T) {
	m := newMachine(t, memstore.New(), Config{})
	bot := m.redeem(t, "writer", store.KindBot, store.RankWorking, 0)
	op := writeNote("general/a", "x", nil)
	run := op.Run
	op.Run = func(ctx context.Context, tx *Tx) (answer.Answer, error) {
		tx.Via("assignee")
		tx.Via("")
		return run(ctx, tx)
	}
	wantCode(t, m.svc.Do(context.Background(), req(bot, "note", "write", "general/a"), op), obs.OK)
	r := rowsFor(logRows(t, m), "note", "write")[0]
	if !strings.HasPrefix(r.Via, "assignee grant:") || r.Override {
		t.Errorf("via: %+v", r)
	}
}
