package supabase

import (
	"context"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/demo"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

// Workspace statuses, as Supabase stores them.
const (
	StatusActive    = "active"
	StatusPastDue   = "past_due"
	StatusCancelled = "cancelled"
	StatusDeleting  = "deleting"
)

// Caps are a plan's limits. The service enforces them.
type Caps struct {
	MaxFileBytes int64
	MaxBlobBytes int64
	MaxBots      int
	MaxHumans    int
}

// PlanStatus is everything the service caches about a workspace's account.
type PlanStatus struct {
	Plan   string // "" when no plan is set
	Status string // one of the Status constants
	// Caps is nil when no plan is set.
	Caps *Caps
	// DeleteRequestedAt is set while deletion has been requested.
	DeleteRequestedAt *time.Time
	// PastDueSince is when payment started failing, while it still is.
	PastDueSince *time.Time
	// Visibility is VisibilityPrivate or VisibilityPublic.
	Visibility string
	// Demo is set while the workspace is a demo (until it is kept).
	Demo *demo.State
	// Members is how many people the workspace's organization has: what
	// the plan's cap on humans is measured against.
	Members int
}

type planStatusRow struct {
	Plan              *string    `json:"plan"`
	Status            string     `json:"status"`
	DeleteRequestedAt *time.Time `json:"delete_requested_at"`
	PastDueSince      *time.Time `json:"past_due_since"`
	MaxFileBytes      *int64     `json:"max_file_bytes"`
	MaxBlobBytes      *int64     `json:"max_blob_bytes"`
	MaxBots           *int       `json:"max_bots"`
	MaxHumans         *int       `json:"max_humans"`
	Visibility        string     `json:"visibility"`
	IsDemo            bool       `json:"demo"`
	DemoSeeded        bool       `json:"demo_seeded"`
	CreatedAt         time.Time  `json:"created_at"`
	DemoFirstCallAt   *time.Time `json:"demo_first_call_at"`
	DemoEndsAt        *time.Time `json:"demo_ends_at"`
	DemoExtendedAt    *time.Time `json:"demo_extended_at"`
	Members           int        `json:"members"`
	DemoEndedAt       *time.Time `json:"demo_ended_at"`
}

// PlanStatus reads a workspace's plan, caps and status, and whether its
// deletion has been requested. An unknown workspace is obs.WorkspaceNotFound.
func (c *Client) PlanStatus(ctx context.Context, workspaceID string) (PlanStatus, error) {
	var rows []planStatusRow
	err := c.RPC(ctx, "workspace_plan_status", map[string]string{"workspace_id": workspaceID}, &rows)
	if err != nil {
		if f := failureOf(err); f != nil && f.SQLState == "22P02" {
			// Not a uuid: no workspace can have that id.
			return PlanStatus{}, obs.E(obs.WorkspaceNotFound, "supabase: plan status: id is not a workspace id", err)
		}
		return PlanStatus{}, err
	}
	if len(rows) == 0 {
		return PlanStatus{}, obs.E(obs.WorkspaceNotFound, "supabase: plan status: no such workspace", nil)
	}
	r := rows[0]
	ps := PlanStatus{Status: r.Status, DeleteRequestedAt: r.DeleteRequestedAt, PastDueSince: r.PastDueSince, Visibility: r.Visibility, Members: r.Members}
	if r.Plan != nil {
		ps.Plan = *r.Plan
	}
	if r.IsDemo {
		ps.Demo = &demo.State{Seeded: r.DemoSeeded, MadeAt: r.CreatedAt, FirstCallAt: r.DemoFirstCallAt,
			EndsAt: r.DemoEndsAt, ExtendedAt: r.DemoExtendedAt, EndedAt: r.DemoEndedAt}
	}
	if r.MaxFileBytes != nil && r.MaxBlobBytes != nil && r.MaxBots != nil && r.MaxHumans != nil {
		ps.Caps = &Caps{
			MaxFileBytes: *r.MaxFileBytes,
			MaxBlobBytes: *r.MaxBlobBytes,
			MaxBots:      *r.MaxBots,
			MaxHumans:    *r.MaxHumans,
		}
	}
	return ps, nil
}
