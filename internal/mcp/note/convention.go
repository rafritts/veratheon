package note

import (
	"context"
	"fmt"
	"strings"

	"github.com/rafritts/veratheon/internal/mcp/answer"
	"github.com/rafritts/veratheon/internal/store"
	"github.com/rafritts/veratheon/internal/workspace"
)

// ConventionInlineBytes is the longest Convention a briefing shows whole;
// a longer one is shown by its title and the call that reads it.
const ConventionInlineBytes = 600

// conventionCheck tells the writer of a note under library/ that it is a
// Convention and how briefings show it.
func conventionCheck(ctx context.Context, tx *workspace.Tx, a *answer.Answer, path string) error {
	if a.Refused() || a.Status == nil || !strings.HasPrefix(path, ConventionsFolder) {
		return nil
	}
	n, err := store.NoteByPath(ctx, tx.Conn, path)
	if err != nil {
		return err
	}
	found := "this note is one, shown whole in the briefing"
	if size := len(strings.TrimSpace(n.Body)); size > ConventionInlineBytes {
		found = fmt.Sprintf("this note is one; at %s, over %s, briefings show its title and note op=read path=%s", answer.Size(size), answer.Size(ConventionInlineBytes), path)
	}
	a.Status.Checked.Add("Convention", found)
	return nil
}
