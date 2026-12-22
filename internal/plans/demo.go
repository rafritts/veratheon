package plans

import (
	"context"
	"database/sql"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/demo"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

// A demo workspace's account, as the gate and the scheduled purge see it
// (ARCHITECTURE.md section 9, "Demo workspaces").

// DemoGate refuses every call to a demo that is over, with obs.DemoEnded.
// An answer that says the time ran out is asked again first: another
// machine may have extended the demo since this one cached it.
func (b *Book) DemoGate(ctx context.Context, workspaceID string, a Answer) (Answer, error) {
	if a.Demo == nil || !a.Demo.Over(b.cfg.Now()) {
		return a, nil
	}
	if a.Demo.EndedAt == nil {
		fresh, err := b.fetch(ctx, workspaceID)
		if err != nil {
			return a, err
		}
		if fresh.Known {
			a = fresh
		}
		if a.Demo == nil || !a.Demo.Over(b.cfg.Now()) {
			return a, nil
		}
	}
	return a, obs.E(obs.DemoEnded, "demo workspace over", endedSaid{*a.Demo})
}

// SetDemoClock records a demo's clock as Supabase started it, so this
// machine's next call meets it without asking again.
func (b *Book) SetDemoClock(workspaceID string, firstCall, endsAt time.Time) {
	b.mu.Lock()
	defer b.mu.Unlock()
	e := b.entries[workspaceID]
	if e == nil || e.answer.Demo == nil {
		return
	}
	d := *e.answer.Demo
	d.FirstCallAt, d.EndsAt = &firstCall, &endsAt
	e.answer.Demo = &d
}

// IsDemo reports whether this machine knows the workspace to be a demo.
func (b *Book) IsDemo(workspaceID string) bool { return b.Cached(workspaceID).Demo != nil }

// Now is the book's clock.
func (b *Book) Now() time.Time { return b.cfg.Now() }

type endedSaid struct{ s demo.State }

func (e endedSaid) Error() string { return "demo ended" }
func (e endedSaid) Say() string   { return demo.Ended(e.s) }

// NeverCopied is checkout.Hooks.NoCopies: a demo's file is never copied,
// neither as a retained copy nor with the second provider. It reads the
// plan's answer the file itself holds, which Limit writes before every op.
func NeverCopied(ctx context.Context, conn *sql.Conn) (bool, error) {
	a, err := readMeta(ctx, conn)
	return a.Demo != nil, err
}
