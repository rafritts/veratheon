package workspace

import (
	"context"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
)

// askForGrant is how a refusal for a missing Grant tells the caller to ask
// for it: the desk call that files the request with the exact Grant, which
// the librarian or the human grants in one call. desk op=file says who
// resolves it.
func askForGrant(_ context.Context, _ *Tx, missing string) (fix *answer.Call, ask string) {
	c := answer.AskForGrant(missing)
	return &c, ""
}
