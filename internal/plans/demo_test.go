package plans

import (
	"context"
	"testing"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/demo"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/supabase"
)

// The gate lets a demo through until its clock runs out, asks Supabase
// again before refusing (another machine may have extended it), and then
// refuses demo_ended with the sentence a bot is shown.
func TestDemoGate(t *testing.T) {
	ctx := context.Background()
	src := &source{}
	b, c := newBook(src)
	first, ends := c.now(), c.now().Add(demo.Clock)
	live := supabase.PlanStatus{Plan: demo.Plan, Status: supabase.StatusActive, Caps: caps(5e6),
		Demo: &demo.State{MadeAt: first, FirstCallAt: &first, EndsAt: &ends}}
	src.set(live, nil)
	a, err := b.Get(ctx, ws)
	if err != nil || a.Demo == nil {
		t.Fatalf("get: %+v %v", a, err)
	}
	if _, err := b.DemoGate(ctx, ws, a); err != nil {
		t.Fatalf("a live demo refused: %v", err)
	}
	if !b.IsDemo(ws) {
		t.Fatal("IsDemo")
	}

	c.add(demo.Clock + time.Second)
	extended := ends.Add(demo.Extension)
	ext := live
	ext.Demo = &demo.State{MadeAt: first, FirstCallAt: &first, EndsAt: &extended, ExtendedAt: &first}
	src.set(ext, nil)
	asked := src.count()
	if got, err := b.DemoGate(ctx, ws, a); err != nil || *got.Demo.EndsAt != extended || src.count() != asked+1 {
		t.Fatalf("an extension made elsewhere was not seen: %v asked %d", err, src.count()-asked)
	}

	c.add(demo.Extension)
	stale, _ := b.Get(ctx, ws)
	_, err = b.DemoGate(ctx, ws, stale)
	if obs.CodeOf(err) != obs.DemoEnded {
		t.Fatalf("over: %v", err)
	}

	// Not a demo: never refused.
	if _, err := b.DemoGate(ctx, ws, Answer{Known: true}); err != nil {
		t.Fatal(err)
	}
}
