package supabase

import (
	"context"
	"net/http"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

// SQLSTATEs the settings functions answer with (VERATHEON_SUPABASE.md §5).
const (
	sqlCheckViolation = "23514" // a malformed or reserved slug, a bad name or description
	sqlNotInState     = "55000" // archived, deleting, or no deletion to cancel
	sqlBadConfirm     = "22023" // the slug typed back does not match
	sqlRaised         = "P0001" // the grace period is over
	sqlNoData         = "P0002" // no such workspace
	sqlBadUUID        = "22P02"
)

// Settings is a workspace's settings as Supabase holds them.
type Settings struct {
	OrganizationID    string     `json:"organization_id"`
	OrganizationSlug  string     `json:"organization_slug"`
	OrganizationName  string     `json:"organization_name"`
	Slug              string     `json:"slug"`
	Name              string     `json:"name"`
	Description       string     `json:"description"`
	Status            string     `json:"status"`
	ArchivedAt        *time.Time `json:"archived_at"`
	DeleteRequestedAt *time.Time `json:"delete_requested_at"`
	DeletesAt         *time.Time `json:"deletes_at"`
	CreatedAt         time.Time  `json:"created_at"`
	// Visibility is VisibilityPrivate or VisibilityPublic.
	Visibility string `json:"visibility"`
}

// The two visibilities.
const (
	VisibilityPrivate = "private"
	VisibilityPublic  = "public"
)

// SettingsChange is a change to the name, slug and description; nil leaves
// that one as it is.
type SettingsChange struct {
	Name        *string
	Slug        *string
	Description *string
}

// SettingsDiff is each value before and after a change.
type SettingsDiff struct {
	NameBefore        string `json:"name_before"`
	NameAfter         string `json:"name_after"`
	SlugBefore        string `json:"slug_before"`
	SlugAfter         string `json:"slug_after"`
	DescriptionBefore string `json:"description_before"`
	DescriptionAfter  string `json:"description_after"`
}

// WorkspaceSettings reads a workspace's settings. An unknown workspace is
// obs.WorkspaceNotFound.
func (c *Client) WorkspaceSettings(ctx context.Context, workspaceID string) (Settings, error) {
	var rows []Settings
	if err := c.RPC(ctx, "workspace_settings", map[string]string{"workspace_id": workspaceID}, &rows); err != nil {
		return Settings{}, settingsError(err, "read settings")
	}
	if len(rows) == 0 {
		return Settings{}, obs.E(obs.WorkspaceNotFound, "supabase: settings: no such workspace", nil)
	}
	return rows[0], nil
}

// ChangeWorkspaceSettings changes the name, slug and description.
//
//	obs.Conflict    the slug is taken in the organization, or the workspace
//	                is archived or being deleted
//	obs.BadRequest  a value Supabase's checks refuse (a reserved slug)
func (c *Client) ChangeWorkspaceSettings(ctx context.Context, workspaceID string, ch SettingsChange) (SettingsDiff, error) {
	args := map[string]any{"workspace_id": workspaceID, "name": ch.Name, "slug": ch.Slug, "description": ch.Description}
	var rows []SettingsDiff
	if err := c.RPC(ctx, "change_workspace_settings", args, &rows); err != nil {
		return SettingsDiff{}, settingsError(err, "change settings")
	}
	if len(rows) == 0 {
		return SettingsDiff{}, obs.E(obs.Internal, "supabase: change settings: no row returned", nil)
	}
	return rows[0], nil
}

// SetWorkspaceArchived archives the workspace or brings it back, and
// returns when it was archived (nil when it is not).
func (c *Client) SetWorkspaceArchived(ctx context.Context, workspaceID string, archived bool) (*time.Time, error) {
	var at *time.Time
	if err := c.RPC(ctx, "set_workspace_archived", map[string]any{"workspace_id": workspaceID, "archived": archived}, &at); err != nil {
		return nil, settingsError(err, "set archived")
	}
	return at, nil
}

// RequestWorkspaceDeletion starts the grace period and returns when it was
// asked for; asking again returns the first time. A confirmation that does
// not match is obs.BadRequest.
func (c *Client) RequestWorkspaceDeletion(ctx context.Context, workspaceID, confirmSlug string) (time.Time, error) {
	var at time.Time
	err := c.RPC(ctx, "request_workspace_deletion", map[string]string{"workspace_id": workspaceID, "confirm_slug": confirmSlug}, &at)
	if err != nil {
		return time.Time{}, settingsError(err, "request deletion")
	}
	return at, nil
}

// CancelWorkspaceDeletion cancels a requested deletion and returns the
// status the workspace goes back to. No deletion to cancel, or the grace
// period over, is obs.Conflict.
func (c *Client) CancelWorkspaceDeletion(ctx context.Context, workspaceID string) (string, error) {
	var status string
	if err := c.RPC(ctx, "cancel_workspace_deletion", map[string]string{"workspace_id": workspaceID}, &status); err != nil {
		return "", settingsError(err, "cancel deletion")
	}
	return status, nil
}

// SetWorkspaceVisibility makes the workspace public or private and returns
// the visibility it had. Going public needs the slug typed back
// (obs.BadRequest when it does not match); archived or deleting is
// obs.Conflict.
func (c *Client) SetWorkspaceVisibility(ctx context.Context, workspaceID, visibility, confirmSlug string) (string, error) {
	args := map[string]any{"workspace_id": workspaceID, "visibility": visibility, "confirm_slug": nil}
	if confirmSlug != "" {
		args["confirm_slug"] = confirmSlug
	}
	var before string
	if err := c.RPC(ctx, "set_workspace_visibility", args, &before); err != nil {
		return "", settingsError(err, "set visibility")
	}
	return before, nil
}

// IsOwner reports whether the human whose session token this is owns the
// workspace's organization, asked with their own token as Seat is.
func (c *Client) IsOwner(ctx context.Context, humanToken, workspaceID string) (bool, error) {
	if humanToken == "" {
		return false, obs.E(obs.NoCredential, "supabase: ownership: no human token", nil)
	}
	var owner bool
	err := c.rpcWith(ctx, humanToken, "is_workspace_owner", map[string]string{"workspace_id": workspaceID}, &owner)
	if err != nil {
		if f := failureOf(err); f != nil {
			switch {
			case f.Status == http.StatusUnauthorized:
				return false, obs.E(obs.BadCredential, "supabase: ownership: human token refused", err)
			case f.SQLState == sqlBadUUID:
				return false, nil
			}
		}
		return false, err
	}
	return owner, nil
}

// settingsError gives a settings function's refusal the code its caller
// acts on. The message names the step, never the values.
func settingsError(err error, step string) error {
	f := failureOf(err)
	if f == nil {
		return err
	}
	switch f.SQLState {
	case sqlUniqueViolation:
		return obs.E(obs.Conflict, "supabase: "+step+": slug taken", err)
	case sqlNotInState:
		return obs.E(obs.Conflict, "supabase: "+step+": not in a state to change", err)
	case sqlRaised:
		return obs.E(obs.Conflict, "supabase: "+step+": grace period over", err)
	case sqlCheckViolation:
		return obs.E(obs.BadRequest, "supabase: "+step+": value refused by a check", err)
	case sqlBadConfirm:
		return obs.E(obs.BadRequest, "supabase: "+step+": confirmation does not match", err)
	case sqlNoData, sqlBadUUID:
		return obs.E(obs.WorkspaceNotFound, "supabase: "+step+": no such workspace", err)
	}
	return err
}

// Slug statuses WorkspaceSlugStatus answers with.
const (
	SlugFree      = "free"
	SlugSame      = "same" // the workspace's own slug
	SlugTaken     = "taken"
	SlugReserved  = "reserved"
	SlugMalformed = "malformed"
)

// WorkspaceSlugStatus says whether the workspace could take a slug: one of
// the Slug constants.
func (c *Client) WorkspaceSlugStatus(ctx context.Context, workspaceID, slug string) (string, error) {
	var status string
	if err := c.RPC(ctx, "workspace_slug_status", map[string]string{"workspace_id": workspaceID, "slug": slug}, &status); err != nil {
		return "", settingsError(err, "slug status")
	}
	return status, nil
}
