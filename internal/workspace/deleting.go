package workspace

import (
	"context"
	"database/sql"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/plans"
	"github.com/rafritts/veratheon-tyrant/internal/store"
)

// deletingRefusal is where a workspace whose deletion was requested refuses
// an op, from the file's own mark (store.SettingDeletion, written by the op
// that requested it). It runs where archivedRefusal does, on both paths:
// inside the write transaction, so a write that lands after the request, on
// any machine, sees it, since writes are ordered by the file; and on every
// read, which refreshes the file first. The account gate before it
// (plans.Book.Gate) refuses from a cached answer that another machine may
// hold for minutes; this does not depend on it. Nil when the op may go
// ahead.
func deletingRefusal(ctx context.Context, conn *sql.Conn, op Op) (*answer.Refusal, error) {
	if op.WhileDeleting {
		return nil, nil
	}
	v, _, err := store.WorkspaceSetting(ctx, conn, store.SettingDeletion)
	if err != nil || v == "" {
		return nil, err
	}
	// The mark is the time it was requested; a mark that does not parse
	// still refuses, without the time.
	var requested *time.Time
	if at, err := store.ParseTime(v); err == nil {
		requested = &at
	}
	return answer.Refuse(plans.DeletingError(requested)), nil
}

// standingRefusal is the workspace's own state refusing an op, from the
// file: deletion requested first, as the account gate orders it, then
// archived.
func standingRefusal(ctx context.Context, conn *sql.Conn, op Op) (*answer.Refusal, error) {
	if refused, err := deletingRefusal(ctx, conn, op); err != nil || refused != nil {
		return refused, err
	}
	return archivedRefusal(ctx, conn, op)
}
