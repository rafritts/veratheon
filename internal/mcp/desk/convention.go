package desk

import (
	"context"
	"strconv"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/refs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

const conventionsFolder = "library/"

// conventionWait is what a request to make a note a Convention leaves
// undone until it is resolved. A Chief of Staff wrote the
// team's workflow in general/ and asked the librarian to make it a
// Convention; the receipt said only that nobody is woken, and the bots
// that started next never saw the note. The receipt says who must act,
// that no briefing shows the note until then, and where process can go
// now: the queue's description, which takers see on their plate and in
// every take. It is "" when the ask names no note outside library/ or is
// not about Conventions.
func conventionWait(ctx context.Context, tx *workspace.Tx, ask, resolver string) (string, []answer.Call, error) {
	low := strings.ToLower(ask)
	if !strings.Contains(low, "convention") && !strings.Contains(low, "library") && !strings.Contains(low, "briefing") {
		return "", nil, nil
	}
	var path string
	var version int
	for _, r := range refs.Parse(ask) {
		if r.Sigil != '#' || r.In > 0 || strings.HasPrefix(r.Name, conventionsFolder) {
			continue
		}
		n, err := store.NoteByPath(ctx, tx.Conn, r.Name)
		if obs.CodeOf(err) == obs.NotFound {
			continue
		}
		if err != nil {
			return "", nil, err
		}
		path, version = n.Path, n.Version
		break
	}
	if path == "" {
		return "", nil, nil
	}
	name := path[strings.LastIndex(path, "/")+1:]
	var b strings.Builder
	b.WriteString("\nUntil " + resolver + " acts, #" + path + " is in nobody's briefing: a briefing shows only the notes in library/. " +
		"Process for a queue's takers can go in the queue's description now; takers see it on their plate and in every take.")
	calls := []answer.Call{answer.C("queue", "change", "queue", "…", "description", "…")}
	if tx.Caller.Rank == store.RankChiefOfStaff || tx.Caller.Rank == store.RankLibrarian || tx.Caller.Rank == store.RankHuman {
		mv := answer.C("note", "move", "path", path, "to", conventionsFolder+name, "based_on", strconv.Itoa(version))
		b.WriteString(" Your rank writes library/ too, so you need not wait: " + mv.String())
		calls = append([]answer.Call{mv}, calls...)
	}
	return b.String(), calls, nil
}
