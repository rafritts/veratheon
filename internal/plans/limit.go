package plans

import (
	"context"
	"database/sql"
	"encoding/json"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/sqlite"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/supabase"
)

// metaKey is where the last answer is cached in the workspace file
// (VERATHEON_APP.md section 9: "cached plan and caps, when they were last
// refreshed").
const metaKey = "plans.answer"

// Limit runs on the working copy before an op, inside the write's
// transaction (workspace.Config.Limit). It keeps the file's cached answer
// current, or learns from it when memory has none, and caps the file at the
// plan's size with SQLite's max_page_count. explain turns a write SQLite
// refused at the cap into obs.SizeCap with the sentence that says how full
// the file is. lift removes the cap once the op is over, so the service's
// own bookkeeping (the audit row) is never refused; calling it twice is
// harmless.
func (b *Book) Limit(ctx context.Context, conn *sql.Conn, workspaceID string) (explain func(error) error, lift func(), err error) {
	a := b.Cached(workspaceID)
	if a.Known {
		a.NoPlanCaps = nil
		if d := b.cfg.Default; a.Caps == nil && d != (supabase.Caps{}) {
			a.NoPlanCaps = &d
		}
		if err := writeMeta(ctx, conn, a); err != nil {
			return nil, nil, err
		}
	} else if a, err = readMeta(ctx, conn); err != nil {
		return nil, nil, err
	} else if a.Known {
		b.seed(workspaceID, a)
	}
	limit := b.Limits(a)[FileBytes]
	if !a.Known || limit <= 0 {
		return nil, func() {}, nil
	}
	if err := sqlite.SetMaxBytes(ctx, conn, limit); err != nil {
		return nil, nil, obs.E(obs.Internal, "apply the file size cap", err)
	}
	lifted := false
	lift = func() {
		if lifted {
			return
		}
		lifted = true
		if err := sqlite.SetMaxBytes(context.WithoutCancel(ctx), conn, 0); err != nil {
			obs.Fail(ctx, "lift the file size cap", obs.E(obs.Internal, "set max_page_count", err))
		}
	}
	explain = func(err error) error {
		if !sqlite.IsFull(err) {
			return err
		}
		used, _, _ := sqlite.Size(context.WithoutCancel(ctx), conn)
		return obs.E(obs.SizeCap, "workspace file at its size cap", &CapError{Cap: FileBytes, Used: used, Limit: limit, NoPlan: a.Caps == nil})
	}
	return explain, lift, nil
}

// CheckPrincipal refuses, with obs.PlanCap, a new bot or guest that would
// take the workspace past its plan's cap on bots (bots and guests
// together). Call it on the working copy before the principal is inserted.
// Humans are not counted here: the cap on humans is the organization's
// members, checked by seat when a human calls (CheckSeat).
func (b *Book) CheckPrincipal(ctx context.Context, conn *sql.Conn, workspaceID string, kind store.Kind) error {
	a := b.Cached(workspaceID)
	if !a.Known || kind == store.KindHuman {
		return nil
	}
	limit := b.Limits(a)[Bots]
	if limit <= 0 {
		return nil
	}
	n, err := store.CountPrincipals(ctx, conn)
	if err != nil {
		return err
	}
	used := int64(n[store.KindBot] + n[store.KindGuest])
	if used+1 > limit {
		return obs.E(obs.PlanCap, "plan cap on bots reached", &CapError{Cap: Bots, Used: used, Limit: limit, Adding: 1, NoPlan: a.Caps == nil})
	}
	return nil
}

// CheckSeat refuses, with obs.HumansCap, a human whose seat in the
// workspace (supabase.Seat.Number) is past its cap on humans: the plan's,
// or the service's caps for a workspace with no plan. Nothing is refused
// while the account is unknown, as for every other cap.
func (b *Book) CheckSeat(ctx context.Context, workspaceID string, seat, members int) error {
	a, err := b.Get(ctx, workspaceID)
	if err != nil || !a.Known {
		return err
	}
	limit := b.Limits(a)[Humans]
	if limit <= 0 || int64(seat) <= limit {
		return nil
	}
	return obs.E(obs.HumansCap, "human past the workspace's cap on humans",
		&SeatError{Seat: seat, Members: members, Limit: limit, NoPlan: a.Caps == nil})
}

func writeMeta(ctx context.Context, conn *sql.Conn, a Answer) error {
	b, err := json.Marshal(a)
	if err != nil {
		return obs.E(obs.Internal, "encode the cached plan", err)
	}
	old, _, err := store.MetaGet(ctx, conn, metaKey)
	if err != nil || old == string(b) {
		return err
	}
	return store.MetaSet(ctx, conn, metaKey, string(b))
}

// readMeta reads the cached answer. A missing or unreadable one is unknown:
// the cache is a convenience, never a reason to refuse.
func readMeta(ctx context.Context, conn *sql.Conn) (Answer, error) {
	v, ok, err := store.MetaGet(ctx, conn, metaKey)
	if err != nil || !ok {
		return Answer{}, err
	}
	var a Answer
	if json.Unmarshal([]byte(v), &a) != nil {
		return Answer{}, nil
	}
	a.Known = true
	return a, nil
}

// FromFile is the plan's last answer as the workspace file holds it, for a
// bot reading its own workspace's caps. Known is false when the file holds
// none.
func FromFile(ctx context.Context, conn *sql.Conn) (Answer, error) { return readMeta(ctx, conn) }
