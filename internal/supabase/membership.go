package supabase

import (
	"context"
	"net/http"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

// Seat is a human's place among the members of a workspace's organization
// (VERATHEON_SUPABASE.md, workspace_seat): owners first, then members, each
// by when they joined, with a demo's maker first in their demo. The plan's
// cap on humans lets in the first Number places.
type Seat struct {
	// Member is false for a human outside the organization, and for a
	// workspace that does not exist; the rest is zero then.
	Member bool
	// Number is the human's place, from 1.
	Number int
	// Members is how many people the organization has.
	Members int
}

// Seat asks, with the human's own session token, for their seat in the
// workspace, so Supabase answers for that human alone. The caller caches the
// answer for 60 seconds.
//
// A token Supabase rejects (expired, forged) is obs.BadCredential. The
// service verifies the token's signature before asking, so this is rare.
func (c *Client) Seat(ctx context.Context, humanToken, workspaceID string) (Seat, error) {
	if humanToken == "" {
		return Seat{}, obs.E(obs.NoCredential, "supabase: seat: no human token", nil)
	}
	var rows []struct {
		Seat    int `json:"seat"`
		Members int `json:"members"`
	}
	err := c.rpcWith(ctx, humanToken, "workspace_seat", map[string]string{"workspace_id": workspaceID}, &rows)
	if err != nil {
		if f := failureOf(err); f != nil {
			switch {
			case f.Status == http.StatusUnauthorized:
				return Seat{}, obs.E(obs.BadCredential, "supabase: seat: human token refused", err)
			case f.SQLState == "22P02":
				// Not a uuid: nobody is a member of it.
				return Seat{}, nil
			}
		}
		return Seat{}, err
	}
	if len(rows) == 0 {
		return Seat{}, nil
	}
	return Seat{Member: true, Number: rows[0].Seat, Members: rows[0].Members}, nil
}
