package supabase

import (
	"context"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

// Codes are passed as their hash (identity.HashCode, 64 hex characters). The
// code itself never reaches Supabase.

// The SQLSTATE for a hash that is already recorded.
const sqlUniqueViolation = "23505"

// RecordCode records a new one-time code for a workspace and returns when it
// expires (five minutes on, by the database's clock). A hash already present
// is obs.Conflict.
func (c *Client) RecordCode(ctx context.Context, codeHash, workspaceID string) (time.Time, error) {
	var expires time.Time
	err := c.RPC(ctx, "record_one_time_code",
		map[string]string{"code_hash": codeHash, "workspace_id": workspaceID}, &expires)
	if err != nil {
		if f := failureOf(err); f != nil && f.SQLState == sqlUniqueViolation {
			return time.Time{}, obs.E(obs.Conflict, "supabase: record code: hash already recorded", err)
		}
		return time.Time{}, err
	}
	return expires, nil
}

// A code is redeemed in two steps, so that a code the workspace refuses
// (its plan's cap on bots, a name already taken) is not spent: PeekCode
// learns the workspace without touching the code; the redemption then runs
// in the workspace file, whose own row of the code is the single-use guard
// (taken under the write lock); ConsumeCode marks the code used in
// Supabase only once the file accepted it.

// PeekCode returns the workspace a valid code belongs to, without spending
// it.
//
//	obs.CodeUsed       the code was redeemed before
//	obs.CodeExpired    the code lapsed unused
//	obs.BadCredential  no such code
func (c *Client) PeekCode(ctx context.Context, codeHash string) (string, error) {
	var rows []struct {
		WorkspaceID *string `json:"workspace_id"`
		Outcome     string  `json:"outcome"`
	}
	if err := c.RPC(ctx, "peek_one_time_code", map[string]string{"code_hash": codeHash}, &rows); err != nil {
		return "", err
	}
	if len(rows) != 1 {
		return "", obs.Ef(obs.Internal, nil, "supabase: peek code: %d rows, want 1", len(rows))
	}
	r := rows[0]
	switch r.Outcome {
	case "valid":
		if r.WorkspaceID == nil {
			return "", obs.E(obs.Internal, "supabase: peek code: valid without a workspace", nil)
		}
		return *r.WorkspaceID, nil
	case "used":
		return "", obs.E(obs.CodeUsed, "supabase: peek code: already used", nil)
	case "expired":
		return "", obs.E(obs.CodeExpired, "supabase: peek code: expired", nil)
	case "unknown":
		return "", obs.E(obs.BadCredential, "supabase: peek code: no such code", nil)
	}
	return "", obs.Ef(obs.Internal, nil, "supabase: peek code: unexpected outcome %q", r.Outcome)
}

// ConsumeCode marks a code used, after the workspace accepted it. A code
// already marked is obs.CodeUsed: the file's own guard let one redemption
// through, so a second consumer means two machines raced and the file
// stopped the other.
func (c *Client) ConsumeCode(ctx context.Context, codeHash string) error {
	var marked bool
	if err := c.RPC(ctx, "consume_one_time_code", map[string]string{"code_hash": codeHash}, &marked); err != nil {
		return err
	}
	if !marked {
		return obs.E(obs.CodeUsed, "supabase: consume code: already used or unknown", nil)
	}
	return nil
}
