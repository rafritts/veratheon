package library

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/demo"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb/verbtest"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
)

type extender struct {
	ends     time.Time
	extended bool
	calls    int
}

func (e *extender) ExtendDemo(context.Context, string) (time.Time, bool, error) {
	e.calls++
	if e.extended {
		return e.ends, false, nil
	}
	e.ends, e.extended = e.ends.Add(demo.Extension), true
	return e.ends, true, nil
}

// The Chief of Staff extends a demo once; a librarian may not; a workspace
// that is not a demo has nothing to extend; extend is sent alone and true.
func TestExtendDemoOnce(t *testing.T) {
	w := verbtest.New(t)
	chief := w.Redeem("chief", store.KindBot, store.RankChiefOfStaff)
	keeper := w.Redeem("keeper", store.KindBot, store.RankLibrarian)
	ends := time.Date(2026, 12, 5, 14, 15, 0, 0, time.UTC)
	ext := &extender{ends: ends}
	v := New(Config{Demos: ext})
	s := demo.State{MadeAt: ends.Add(-16 * time.Minute), FirstCallAt: &ends, EndsAt: &ends}
	ctx := demo.With(context.Background(), s)

	verbtest.Want(t, w.Do(w.A, chief, v, "workspace", verb.Args{"extend": true}), obs.Conflict)
	verbtest.Want(t, w.DoContext(ctx, w.A, keeper, v, "workspace", verb.Args{"extend": true}), obs.RankRequired)
	a := w.DoContext(ctx, w.A, chief, v, "workspace", verb.Args{"extend": true})
	verbtest.Want(t, a, obs.OK)
	if !strings.Contains(a.Render(), "the demo now ends at 2026-12-05 14:30 UTC") {
		t.Fatalf("%s", a.Render())
	}
	// The next call meets the state Supabase now holds.
	at := ends.Add(demo.Extension)
	s.EndsAt, s.ExtendedAt = &at, &at
	verbtest.Want(t, w.DoContext(demo.With(context.Background(), s), w.A, chief, v, "workspace", verb.Args{"extend": true}), obs.Conflict)
	if ext.calls != 1 {
		t.Fatalf("Supabase asked %d times", ext.calls)
	}
	for _, bad := range []verb.Args{{"extend": false}, {"extend": true, "name": "x"}} {
		verbtest.Want(t, w.DoContext(ctx, w.A, chief, v, "workspace", bad), obs.BadRequest)
	}
}
