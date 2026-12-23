package workspace

import (
	"context"
	"database/sql"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
)

// deletingRefusal refuses an op when the workspace has a deletion mark in its
// SQLite file, unless op.WhileDeleting is set.
func deletingRefusal(ctx context.Context, conn *sql.Conn, op Op) (*answer.Refusal, error) {
	if op.WhileDeleting {
		return nil, nil
	}
	v, _, err := store.WorkspaceSetting(ctx, conn, store.SettingDeletion)
	if err != nil || v == "" {
		return nil, err
	}
	var requested *time.Time
	if at, err := store.ParseTime(v); err == nil {
		requested = &at
	}
	return &answer.Refusal{Code: obs.WorkspaceDeleting, Why: deletingWhy(requested)}, nil
}

func deletingWhy(requested *time.Time) string {
	if requested == nil {
		return "This workspace's deletion was requested; only reading its settings, enter op=briefing, watch op=overview and cancelling the deletion are served. Nothing was changed."
	}
	deletes := requested.Add(store.DeletionGrace).UTC().Format("2006-01-02 15:04 UTC")
	return "This workspace's deletion was requested; it is deleted for good at " + deletes +
		". Until then only reading its settings, enter op=briefing, watch op=overview and cancelling the deletion (library op=workspace delete=false) are served. Nothing was changed."
}

// standingRefusal checks the workspace's own state from the file:
// deletion requested first, then archived.
func standingRefusal(ctx context.Context, conn *sql.Conn, op Op) (*answer.Refusal, error) {
	if refused, err := deletingRefusal(ctx, conn, op); err != nil || refused != nil {
		return refused, err
	}
	return archivedRefusal(ctx, conn, op)
}
