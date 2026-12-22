package library

import (
	"context"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// CodeRecord records a new one-time code in Supabase from inside Run, once
// the file holds its row and before the answer that shows it is made. The
// answer is stored for replay in the same write, so a code is never shown
// that Supabase does not know: if recording fails, Run fails, nothing is
// stored, and a retry with the same request id makes a new code.
//
// A code recorded here whose write then fails is harmless: redemption finds
// no row of it in the file and refuses it, and it lapses in 5 minutes.
type CodeRecord struct {
	Codes Recorder
	Hash  string
	done  string // the workspace it was recorded for: a rerun of Run records it once
}

// Record records the code for tx's workspace, unless this is a dry run or
// an earlier run of the same call already did.
func (c *CodeRecord) Record(ctx context.Context, tx *workspace.Tx) error {
	if tx.DryRun || c.done == tx.WorkspaceID {
		return nil
	}
	if c.Codes == nil {
		return obs.E(obs.Internal, "no recorder for one-time codes", nil)
	}
	if _, err := c.Codes.RecordCode(ctx, c.Hash, tx.WorkspaceID); err != nil {
		return err
	}
	c.done = tx.WorkspaceID
	return nil
}
