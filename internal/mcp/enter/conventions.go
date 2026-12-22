package enter

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/grants"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/note"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// A Convention short enough is shown whole in the briefing, so a bot has
// the workspace's rules without a call per note: bots shown only the list
// of titles never opened the notes. A long one is named
// with the call that reads it, and the inline text is held to a total.
const (
	conventionInlineBytes = note.ConventionInlineBytes
	conventionsInlineMax  = 3000
)

// writeConventions writes the briefing's Conventions block and returns how
// many there are.
func writeConventions(ctx context.Context, conn *sql.Conn, who workspace.Caller, line func(string, ...any)) (int, error) {
	notes, total, err := store.NotesUnder(ctx, conn, libraryFolder, maxConventions)
	if err != nil {
		return 0, err
	}
	// A Chief of Staff had to guess that a note under
	// library/ becomes a Convention; the two who write them are told.
	writes := ""
	if who.Rank == store.RankChiefOfStaff || who.Rank == store.RankLibrarian {
		writes = fmt.Sprintf("You write them: each note under %s is one, in every bot's briefing, whole up to %s.", libraryFolder, answer.Size(conventionInlineBytes))
	}
	if total == 0 {
		line("\nConventions (%s): none written yet.", libraryFolder)
		if writes != "" {
			line("%s", writes)
		}
		return 0, nil
	}
	gw := grants.Who{ID: who.ID, Name: who.Name, Kind: who.Kind, Rank: who.Rank, Groups: who.Groups}
	d, err := grants.Decide(ctx, conn, gw, grants.Read, grants.Folder(libraryFolder))
	if err != nil {
		return 0, err
	}
	reads := d.Allowed
	line("\nConventions (%s, %d): how this workspace is run. Read them first; they win over the guide.", libraryFolder, total)
	if writes != "" {
		line("%s", writes)
	}
	room := conventionsInlineMax
	for _, n := range notes {
		head := "  " + n.Path
		if n.Title != "" {
			head += "  " + n.Title
		}
		if !reads {
			line("%s", head)
			continue
		}
		full, err := store.NoteByPath(ctx, conn, n.Path)
		if err != nil {
			return 0, err
		}
		body := strings.TrimSpace(full.Body)
		if len(body) <= conventionInlineBytes && len(body) <= room {
			room -= len(body)
			if !strings.Contains(body, "\n") && len(head)+len(body) < 160 {
				line("%s: %s", head, body)
				continue
			}
			line("%s:\n%s", head, indentBy(body, "      "))
			continue
		}
		line("%s · %s: note op=read path=%s", head, answer.Size(len(full.Body)), n.Path)
	}
	if total > len(notes) {
		line("  … and %d more under %s: look at=%s", total-len(notes), libraryFolder, libraryFolder)
	}
	return total, nil
}

func indentBy(s, pre string) string {
	return pre + strings.ReplaceAll(s, "\n", "\n"+pre)
}
