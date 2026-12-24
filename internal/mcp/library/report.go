package library

import (
	"strings"

	"github.com/rafritts/veratheon/internal/mcp/answer"
	"github.com/rafritts/veratheon/internal/workspace"
)

// dryRunLead heads every dry run, so the block cannot be mistaken for a
// change that happened.
const dryRunLead = "dry run: nothing was changed. Below is exactly what this call would do without dry_run=true."

// finish makes the answer to a change. In a dry run the change was made
// and is rolled back by the service; the answer says so.
func finish(tx *workspace.Tx, st *answer.Status, lead string, next ...answer.Call) answer.Answer {
	a := answer.Answer{Status: st, Body: lead, Next: next}
	if tx.DryRun {
		st.Did += "  · dry run: not applied"
		a.Body = strings.TrimSpace(dryRunLead + "\n" + lead)
	}
	return a
}
