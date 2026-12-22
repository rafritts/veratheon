package supabase

import (
	"context"
	"net/http"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/demo"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

// Demo workspaces (VERATHEON_SUPABASE.md §3 and §5). Making one and reading
// one are the human's, asked with their own token; the clock, the
// extension, the verdict, the end and keeping are the service's.

const sqlUnique = "23505"

// DemoInfo is one demo as the website is shown it: Supabase's demo_workspace
// row. State is waiting, live, ended or kept.
type DemoInfo struct {
	ID          string     `json:"id"`
	Slug        string     `json:"slug"`
	Name        string     `json:"name"`
	State       string     `json:"state"`
	Seeded      bool       `json:"seeded"`
	CreatedAt   time.Time  `json:"created_at"`
	FirstCallAt *time.Time `json:"first_call_at"`
	EndsAt      *time.Time `json:"ends_at"`
	DeletesAt   *time.Time `json:"deletes_at"`
	ExtendedAt  *time.Time `json:"extended_at"`
	EndedAt     *time.Time `json:"ended_at"`
	KeptAt      *time.Time `json:"kept_at"`
	Verdict     *string    `json:"verdict"`
	VerdictBy   *string    `json:"verdict_by"`
	VerdictAt   *time.Time `json:"verdict_at"`
}

// NewDemo is the workspace create_demo_workspace made.
type NewDemo struct {
	ID             string `json:"id"`
	OrganizationID string `json:"organization_id"`
	Slug           string `json:"slug"`
	Name           string `json:"name"`
	Seeded         bool   `json:"demo_seeded"`
}

// CreateDemo makes a demo workspace in the organization, as the human whose
// token this is.
//
//	obs.NotFound        the human does not own that organization
//	obs.DemoLive        the human already has a live demo
//	obs.DemoDailyLimit  the human made three in the last 24 hours
func (c *Client) CreateDemo(ctx context.Context, humanToken, organizationID string, seeded bool) (NewDemo, error) {
	var out NewDemo
	err := c.rpcWith(ctx, humanToken, "create_demo_workspace",
		map[string]any{"organization_id": organizationID, "seeded": seeded}, &out)
	if f := failureOf(err); f != nil {
		switch {
		case f.Status == http.StatusUnauthorized:
			return out, obs.E(obs.BadCredential, "supabase: create demo: human token refused", err)
		case f.SQLState == "42501" || f.SQLState == sqlBadUUID:
			return out, obs.E(obs.NotFound, "supabase: create demo: not an owner of the organization", err)
		case f.SQLState == sqlUnique:
			return out, obs.E(obs.DemoLive, "supabase: create demo: a live demo exists", err)
		case f.SQLState == sqlRaised:
			return out, obs.E(obs.DemoDailyLimit, "supabase: create demo: three made today", err)
		}
	}
	return out, err
}

// DemoWorkspace reads one demo as the human whose token this is; false when
// it is not a demo or not theirs.
func (c *Client) DemoWorkspace(ctx context.Context, humanToken, workspaceID string) (DemoInfo, bool, error) {
	var rows []DemoInfo
	err := c.rpcWith(ctx, humanToken, "demo_workspace", map[string]string{"workspace_id": workspaceID}, &rows)
	if f := failureOf(err); f != nil {
		switch {
		case f.Status == http.StatusUnauthorized:
			return DemoInfo{}, false, obs.E(obs.BadCredential, "supabase: demo: human token refused", err)
		case f.SQLState == sqlBadUUID:
			return DemoInfo{}, false, nil
		}
	}
	if err != nil || len(rows) == 0 {
		return DemoInfo{}, false, err
	}
	return rows[0], true, nil
}

// StartDemoClock starts a demo's clock at its first bot call, or returns
// the times it already has. started is false when the demo is not waiting
// or live.
func (c *Client) StartDemoClock(ctx context.Context, workspaceID string) (firstCall, endsAt time.Time, started bool, err error) {
	var rows []struct {
		FirstCallAt time.Time `json:"first_call_at"`
		EndsAt      time.Time `json:"ends_at"`
	}
	if err := c.RPC(ctx, "start_demo_clock", map[string]string{"workspace_id": workspaceID}, &rows); err != nil {
		return time.Time{}, time.Time{}, false, err
	}
	if len(rows) == 0 {
		return time.Time{}, time.Time{}, false, nil
	}
	return rows[0].FirstCallAt, rows[0].EndsAt, true, nil
}

// ExtendDemo extends a live demo once. extended is false when it had been
// extended already; endsAt is its end either way. A demo that is not live
// is obs.DemoEnded.
func (c *Client) ExtendDemo(ctx context.Context, workspaceID string) (endsAt time.Time, extended bool, err error) {
	var rows []struct {
		EndsAt   time.Time `json:"ends_at"`
		Extended bool      `json:"extended"`
	}
	if err := c.RPC(ctx, "extend_demo_workspace", map[string]string{"workspace_id": workspaceID}, &rows); err != nil {
		return time.Time{}, false, demoError(err, "extend demo")
	}
	if len(rows) == 0 {
		return time.Time{}, false, obs.E(obs.Internal, "supabase: extend demo: no answer row", nil)
	}
	return rows[0].EndsAt, rows[0].Extended, nil
}

// RecordDemoVerdict keeps the Chief of Staff's verdict with the workspace's
// row, replacing an earlier one. by is the bot's name.
func (c *Client) RecordDemoVerdict(ctx context.Context, workspaceID, verdict, by string) (time.Time, error) {
	var at time.Time
	err := c.RPC(ctx, "record_demo_verdict", map[string]string{"workspace_id": workspaceID, "verdict": verdict, "by": by}, &at)
	return at, demoError(err, "record verdict")
}

// LiveDemo is a demo whose content has not been purged.
type LiveDemo struct {
	ID    string
	State demo.State
}

// LiveDemos lists every demo whose content has not been purged, for the
// scheduled job, which decides by its own clock which are over.
func (c *Client) LiveDemos(ctx context.Context) ([]LiveDemo, error) {
	var rows []struct {
		ID          string     `json:"id"`
		CreatedAt   time.Time  `json:"created_at"`
		FirstCallAt *time.Time `json:"first_call_at"`
		EndsAt      *time.Time `json:"ends_at"`
	}
	if err := c.RPC(ctx, "live_demo_workspaces", map[string]any{}, &rows); err != nil {
		return nil, err
	}
	out := make([]LiveDemo, 0, len(rows))
	for _, r := range rows {
		out = append(out, LiveDemo{ID: r.ID, State: demo.State{MadeAt: r.CreatedAt, FirstCallAt: r.FirstCallAt, EndsAt: r.EndsAt}})
	}
	return out, nil
}

// EndDemo marks a demo ended once its content is purged, and removes its
// one-time codes. False when the workspace is not a demo.
func (c *Client) EndDemo(ctx context.Context, workspaceID string) (bool, error) {
	var ok bool
	err := c.RPC(ctx, "end_demo_workspace", map[string]string{"workspace_id": workspaceID}, &ok)
	return ok, err
}

// KeepDemo makes a waiting or live demo an ordinary workspace with no plan
// and stops its clock. A demo kept already answers when it was kept.
//
//	obs.DemoEnded  it is not a waiting or live demo
//	obs.PlanCap    the organization holds its most workspaces
func (c *Client) KeepDemo(ctx context.Context, workspaceID string) (time.Time, error) {
	var at time.Time
	err := c.RPC(ctx, "keep_demo_workspace", map[string]string{"workspace_id": workspaceID}, &at)
	if f := failureOf(err); f != nil && f.SQLState == sqlRaised {
		return at, obs.E(obs.PlanCap, "supabase: keep demo: organization at its workspace limit", err)
	}
	return at, demoError(err, "keep demo")
}

// ClaimDemoPurge reports whether a demo may be purged now: it is still a
// demo (not kept) and the database's clock says it has ended. Supabase
// takes the row's lock, so a keep in flight is seen, and a demo claimed
// can no longer be kept.
func (c *Client) ClaimDemoPurge(ctx context.Context, workspaceID string) (bool, error) {
	var ok bool
	err := c.RPC(ctx, "claim_demo_purge", map[string]string{"workspace_id": workspaceID}, &ok)
	return ok, err
}

// demoError reads the answers every demo function shares.
func demoError(err error, what string) error {
	f := failureOf(err)
	if f == nil {
		return err
	}
	switch f.SQLState {
	case sqlNotInState:
		return obs.E(obs.DemoEnded, "supabase: "+what+": the demo is not live", err)
	case sqlNoData, sqlBadUUID:
		return obs.E(obs.WorkspaceNotFound, "supabase: "+what+": no such workspace", err)
	}
	return err
}
