package supabase

import (
	"context"
	"testing"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

// The settings functions are called with the restricted key, with the
// argument names the migrations give them, and their SQLSTATEs become the
// codes the library op acts on.
func TestSettingsCalls(t *testing.T) {
	ctx := context.Background()
	c, seen := fake(t, 200, `[{"organization_slug":"acme","slug":"finance","name":"Finance","description":"","status":"deleting",
		"archived_at":null,"delete_requested_at":"2026-11-01T00:00:00Z","deletes_at":"2026-12-01T00:00:00Z","created_at":"2026-01-01T00:00:00Z"}]`)
	s, err := c.WorkspaceSettings(ctx, wsID)
	if err != nil || s.Slug != "finance" || s.Status != StatusDeleting || s.DeletesAt == nil || seen.Path != "/rest/v1/rpc/workspace_settings" ||
		seen.Bearer != testRestricted || seen.Body["workspace_id"] != wsID {
		t.Fatalf("settings: %+v %v %+v", s, err, seen)
	}

	name := "Money"
	c, seen = fake(t, 200, `[{"name_before":"Finance","name_after":"Money","slug_before":"finance","slug_after":"finance","description_before":"","description_after":""}]`)
	d, err := c.ChangeWorkspaceSettings(ctx, wsID, SettingsChange{Name: &name})
	if err != nil || d.NameAfter != "Money" || seen.Body["name"] != "Money" || seen.Body["slug"] != nil {
		t.Fatalf("change: %+v %v %+v", d, err, seen.Body)
	}
	c, seen = fake(t, 200, `"2026-11-26T09:00:00Z"`)
	if _, err := c.RequestWorkspaceDeletion(ctx, wsID, "finance"); err != nil || seen.Body["confirm_slug"] != "finance" {
		t.Fatalf("request deletion: %v %+v", err, seen.Body)
	}
	c, _ = fake(t, 200, `null`)
	if at, err := c.SetWorkspaceArchived(ctx, wsID, false); err != nil || at != nil {
		t.Fatalf("unarchive: %v %v", at, err)
	}
	c, seen = fake(t, 200, `"taken"`)
	if st, err := c.WorkspaceSlugStatus(ctx, wsID, "sales"); err != nil || st != SlugTaken || seen.Body["slug"] != "sales" {
		t.Fatalf("slug status: %q %v", st, err)
	}
	c, seen = fake(t, 200, `true`)
	if own, err := c.IsOwner(ctx, "human-token", wsID); err != nil || !own || seen.Bearer != "human-token" {
		t.Fatalf("owner: %v %v %+v", own, err, seen)
	}

	for _, e := range []struct {
		state string
		code  obs.Code
	}{
		{"23505", obs.Conflict}, {"55000", obs.Conflict}, {"P0001", obs.Conflict},
		{"23514", obs.BadRequest}, {"22023", obs.BadRequest}, {"P0002", obs.WorkspaceNotFound}, {"22P02", obs.WorkspaceNotFound},
	} {
		c, _ := fake(t, 400, `{"code":"`+e.state+`","message":"MARKER"}`)
		_, err := c.ChangeWorkspaceSettings(ctx, wsID, SettingsChange{Name: &name})
		wantCode(t, err, e.code)
	}
	c, _ = fake(t, 200, `[]`)
	_, err = c.WorkspaceSettings(ctx, wsID)
	wantCode(t, err, obs.WorkspaceNotFound)
}
