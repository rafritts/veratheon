package workspace

import (
	"context"
	"testing"

	"github.com/rafritts/veratheon/internal/mcp/answer"
	"github.com/rafritts/veratheon/internal/obs"
	"github.com/rafritts/veratheon/internal/storage/memstore"
)

// An op's After runs once for a call that was accepted, and never for a
// replay of it, a dry run or a refusal.
func TestAfterRunsOnlyForAnAcceptedCall(t *testing.T) {
	m := newMachine(t, memstore.New(), Config{})
	bot := tyrantCred()
	m.initFile(t)
	afters := 0
	op := func(path string, refuse bool) Op {
		o := writeNote(path, "1", nil)
		if refuse {
			o = Op{Mutates: true, Run: func(context.Context, *Tx) (answer.Answer, error) {
				return answer.Answer{Refusal: &answer.Refusal{Code: obs.RuleBroken, Why: "rule"}}, nil
			}}
		}
		o.After = func(context.Context) { afters++ }
		return o
	}
	ctx := context.Background()
	cases := []struct {
		name   string
		req    Request
		path   string
		refuse bool
		code   obs.Code
		after  int
	}{
		{"accepted", writeReq(bot, "general/one", "1", "a1"), "general/one", false, obs.OK, 1},
		{"replayed", writeReq(bot, "general/one", "1", "a1"), "general/one", false, obs.OK, 0},
		{"dry run", func() Request { r := writeReq(bot, "general/two", "1", ""); r.DryRun = true; return r }(), "general/two", false, obs.OK, 0},
		{"refused", writeReq(bot, "general/three", "1", "a3"), "general/three", true, obs.RuleBroken, 0},
	}
	for _, c := range cases {
		afters = 0
		got := m.svc.Do(ctx, c.req, op(c.path, c.refuse))
		wantCode(t, got, c.code)
		if afters != c.after {
			t.Errorf("%s: After ran %d times, want %d", c.name, afters, c.after)
		}
	}
}
