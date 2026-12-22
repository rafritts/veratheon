package supabase

import (
	"context"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

// MarkFileCreated records that a workspace's file now exists. Calling it
// again keeps the first time. An unknown workspace is obs.WorkspaceNotFound.
func (c *Client) MarkFileCreated(ctx context.Context, workspaceID string) error {
	var found bool
	if err := c.RPC(ctx, "mark_file_created", map[string]string{"workspace_id": workspaceID}, &found); err != nil {
		return err
	}
	if !found {
		return obs.E(obs.WorkspaceNotFound, "supabase: mark file created: no such workspace", nil)
	}
	return nil
}

// FileCreatedAt is when MarkFileCreated first recorded the workspace's
// file; nil while no file was ever made. An unknown workspace is
// obs.WorkspaceNotFound.
func (c *Client) FileCreatedAt(ctx context.Context, workspaceID string) (*time.Time, error) {
	var at *time.Time
	err := c.RPC(ctx, "workspace_file_created_at", map[string]string{"workspace_id": workspaceID}, &at)
	if f := failureOf(err); f != nil && (f.SQLState == sqlNoData || f.SQLState == sqlBadUUID) {
		return nil, obs.E(obs.WorkspaceNotFound, "supabase: file created at: no such workspace", err)
	}
	if err != nil {
		return nil, err
	}
	return at, nil
}
