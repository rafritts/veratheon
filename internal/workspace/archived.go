package workspace

import (
	"context"
	"database/sql"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
)

// archivedRefusal is the one place an archived workspace refuses a change.
// It runs inside the write transaction, before the op, for every op on the
// write path: the MCP door, the human API, support, batch, uploads' commits,
// loads, undo, comments, the desk, codes and their redemption. Because it
// reads the mark in the same transaction the op would change, a write that
// lands after the archive, on any machine, sees it: writes are ordered by
// the file. It also runs on the read path for an Outside op. Nil when the
// op may go ahead.
func archivedRefusal(ctx context.Context, conn *sql.Conn, op Op) (*answer.Refusal, error) {
	if op.WhileArchived || !(op.Mutates || op.Outside) {
		return nil, nil
	}
	a, ok, err := store.Archived(ctx, conn)
	if err != nil || !ok {
		return nil, err
	}
	return answer.Refuse(ArchivedError(a)), nil
}

// ArchivedError is the refusal of a change to an archived workspace: since
// when, by whom, and who can bring it back.
func ArchivedError(a store.Archive) error {
	return obs.E(obs.WorkspaceArchived, "workspace is archived", archivedSaid(a))
}

type archivedSaid store.Archive

func (s archivedSaid) Error() string { return "workspace archived" }

func (s archivedSaid) Say() string {
	by := s.ByName
	if by == "" {
		by = "someone no longer here"
	}
	return "This workspace was archived at " + s.At.UTC().Format("2006-01-02 15:04 UTC") + " by " + by +
		", so it can be read but not changed. Nothing was changed. A Chief of Staff brings it back with" +
		" library op=workspace archive=false, or the human does on the workspace's settings page."
}
