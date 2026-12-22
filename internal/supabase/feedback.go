package supabase

import (
	"context"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

// Feedback is one report a bot wrote for Veratheon's maintainers. It is
// the one thing the service sends that holds a customer's words, and goes
// to ops.feedback, kept apart from the content-free events. Who wrote it is
// not sent: only the kind of caller and its rank.
type Feedback struct {
	Version     string
	WorkspaceID string
	CallerKind  string // bot, guest or human
	Rank        string // chief_of_staff, librarian, or "" for any other
	Verb        string // the verb the report is about, "" when none was named
	Body        string // at most 4000 characters
}

// RecordFeedback stores a report through record_ops_feedback with the ops
// ingest key and returns its id. Without that key it is
// obs.AccountsUnreachable, as Supabase being down is: either way the
// report was not stored.
func (c *Client) RecordFeedback(ctx context.Context, f Feedback) (int64, error) {
	if c.opsIngest == "" {
		return 0, obs.E(obs.AccountsUnreachable, "supabase: no ops ingest key on this machine", nil)
	}
	args := map[string]any{
		"version": f.Version, "workspace_id": f.WorkspaceID, "caller_kind": f.CallerKind,
		"rank": nullable(f.Rank), "verb": nullable(f.Verb), "outcome": nil, "code": nil, "body": f.Body,
	}
	var id int64
	if err := c.rpcWith(ctx, c.opsIngest, "record_ops_feedback", args, &id); err != nil {
		return 0, err
	}
	return id, nil
}

func nullable(s string) any {
	if s == "" {
		return nil
	}
	return s
}
