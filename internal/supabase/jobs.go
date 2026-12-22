package supabase

import (
	"context"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

// Claim is the answer to a job claim.
type Claim struct {
	Claimed bool
	// LastOKStarted is when the last run that finished without error
	// started; zero when there has been none.
	LastOKStarted time.Time
}

// ClaimJob claims a scheduled job for one run on this machine: it succeeds
// when nobody holds the job and its last run finished at least every ago
// (0: whenever it is free). The claim lapses after hold.
func (c *Client) ClaimJob(ctx context.Context, name, holder string, every, hold time.Duration) (Claim, error) {
	var rows []struct {
		Claimed       bool       `json:"claimed"`
		LastOKStarted *time.Time `json:"last_ok_started_at"`
	}
	err := c.RPC(ctx, "claim_job", map[string]any{"name": name, "holder": holder,
		"every_seconds": int(every.Seconds()), "hold_seconds": int(hold.Seconds())}, &rows)
	if err != nil {
		return Claim{}, err
	}
	if len(rows) == 0 {
		return Claim{}, obs.E(obs.Internal, "supabase: claim_job answered no row", nil)
	}
	cl := Claim{Claimed: rows[0].Claimed}
	if rows[0].LastOKStarted != nil {
		cl.LastOKStarted = *rows[0].LastOKStarted
	}
	return cl, nil
}

// FinishJob ends a run this machine claimed. ok records the run's start as
// the last good one. It returns false when the claim had lapsed.
func (c *Client) FinishJob(ctx context.Context, name, holder string, ok bool) (bool, error) {
	var held bool
	err := c.RPC(ctx, "finish_job", map[string]any{"name": name, "holder": holder, "ok": ok}, &held)
	return held, err
}

// DueForPurge lists the workspaces whose deletion grace period is over.
func (c *Client) DueForPurge(ctx context.Context) ([]string, error) {
	var ids []string
	err := c.RPC(ctx, "workspaces_due_for_purge", map[string]any{}, &ids)
	return ids, err
}

// PurgeWorkspace removes a workspace's account rows after its stored data
// is gone. It returns false when there was nothing to remove.
func (c *Client) PurgeWorkspace(ctx context.Context, workspaceID string) (bool, error) {
	var gone bool
	err := c.RPC(ctx, "purge_workspace", map[string]string{"workspace_id": workspaceID}, &gone)
	return gone, err
}
