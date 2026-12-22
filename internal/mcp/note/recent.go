package note

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/roster"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// RecentWindow is how far back "recent" looks for someone else's change.
const RecentWindow = 5 * time.Minute

// Recent is the recent: line for a note: anyone other than the caller who
// changed it within RecentWindow. "" when nobody did.
func Recent(ctx context.Context, tx *workspace.Tx, people *roster.People, noteID int64, current int) (string, error) {
	vs, err := store.NoteVersions(ctx, tx.Conn, noteID, max(0, current-50), 50)
	if err != nil {
		return "", err
	}
	var latest *store.VersionInfo
	names := map[string]bool{}
	for i := range vs {
		v := vs[i]
		if v.Author == tx.Caller.ID || tx.Now.Sub(v.CreatedAt) > RecentWindow {
			continue
		}
		names[people.Name(v.Author)] = true
		latest = &vs[i]
	}
	if latest == nil {
		return "", nil
	}
	if len(names) == 1 {
		return fmt.Sprintf("%s changed this note %s (version %d)", people.Name(latest.Author), answer.Ago(tx.Now, latest.CreatedAt), latest.Version), nil
	}
	return fmt.Sprintf("%s changed this note in the last 5 minutes (latest: version %d by %s, %s)",
		joinNames(names), latest.Version, people.Name(latest.Author), answer.Ago(tx.Now, latest.CreatedAt)), nil
}

func joinNames(set map[string]bool) string {
	var names []string
	for n := range set {
		names = append(names, n)
	}
	sort.Strings(names)
	if len(names) <= 1 {
		return strings.Join(names, "")
	}
	return strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
}
