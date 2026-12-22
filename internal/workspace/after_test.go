package workspace

import (
	"context"
	"testing"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/storage/memstore"
	"github.com/rafritts/veratheon-tyrant/internal/store"
)

// An op's After runs once for a call that was accepted, and never for a
// replay of it, a dry run or a refusal.
func TestAfterRunsOnlyForAnAcceptedCall(t *testing.T) {
	m := newMachine(t, memstore.New(), Config{})
	bot := m.redeem(t, "writer", store.KindBot, store.RankWorking, 0)
	afters := 0
	op := func(path string) Op {
		o := writeNote(path, "1", nil)
		o.After = func(context.Context) { afters++ }
		return o
	}
	ctx := context.Background()
	cases := []struct {
		name  string
		req   Request
		path  string
		code  obs.Code
		after int
	}{
		{"accepted", writeReq(bot, "general/one", "1", "a1"), "general/one", obs.OK, 1},
		{"replayed", writeReq(bot, "general/one", "1", "a1"), "general/one", obs.OK, 0},
		{"dry run", func() Request { r := writeReq(bot, "general/two", "1", ""); r.DryRun = true; return r }(), "general/two", obs.OK, 0},
		{"refused", writeReq(bot, "secret/three", "1", "a3"), "secret/three", obs.NoWriteGrant, 0},
	}
	for _, c := range cases {
		afters = 0
		got := m.svc.Do(ctx, c.req, op(c.path))
		wantCode(t, got, c.code)
		if afters != c.after {
			t.Errorf("%s: After ran %d times, want %d", c.name, afters, c.after)
		}
	}
}
