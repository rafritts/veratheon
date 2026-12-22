package note

import (
	"context"
	"fmt"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// ConventionInlineBytes is the longest Convention a briefing shows whole;
// a longer one is shown by its title and the call that reads it.
const ConventionInlineBytes = 600

// conventionCheck tells the writer of a note under library/ that it is a
// Convention and how briefings show it: a Chief of Staff wrote one and
// could not tell whether bots would see it.
func conventionCheck(ctx context.Context, tx *workspace.Tx, a *answer.Answer, path string) error {
	if a.Refused() || a.Status == nil || !strings.HasPrefix(path, ConventionsFolder) {
		return nil
	}
	n, err := store.NoteByPath(ctx, tx.Conn, path)
	if err != nil {
		return err
	}
	found := "this note is one, shown whole in every bot's briefing"
	if size := len(strings.TrimSpace(n.Body)); size > ConventionInlineBytes {
		found = fmt.Sprintf("this note is one; at %s, over %s, briefings show its title and note op=read path=%s", answer.Size(size), answer.Size(ConventionInlineBytes), path)
	}
	a.Status.Checked.Add("Convention", found)
	// A queue made by rank says so on its receipt, and a Chief of Staff
	// could not tell what let it write here. Rank does, and
	// by design rather than as an override, so there is no by rank: line.
	a.Status.Checked.Add("allowed", "your rank allowed it: Conventions are your rank's to write and no Grant can be made on library/, so this is no override")
	return nil
}
