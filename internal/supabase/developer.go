package supabase

import "context"

// DeveloperWorkspace is one row of the developer's list of workspaces: how
// a workspace's address on the web (organization slug / workspace slug)
// maps to the id the service knows it by.
type DeveloperWorkspace struct {
	Organization string `json:"organization_slug"`
	Slug         string `json:"workspace_slug"`
	ID           string `json:"workspace_id"`
	Status       string `json:"status"`
	FileCreated  bool   `json:"file_created"`
}

// DeveloperWorkspaces lists workspaces for the developer tool, narrowed to
// an organization slug, a workspace slug and a workspace id when given (""
// for any).
func (c *Client) DeveloperWorkspaces(ctx context.Context, organization, slug, id string) ([]DeveloperWorkspace, error) {
	args := map[string]string{}
	if id != "" {
		args["workspace_id"] = id
	}
	if organization != "" {
		args["organization_slug"] = organization
	}
	if slug != "" {
		args["workspace_slug"] = slug
	}
	rows := []DeveloperWorkspace{}
	if err := c.RPC(ctx, "developer_workspaces", args, &rows); err != nil {
		return nil, err
	}
	return rows, nil
}
