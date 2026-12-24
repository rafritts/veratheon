package enter

import (
	"context"
	"database/sql"
	"strings"

	"github.com/rafritts/veratheon/internal/mcp/answer"
	"github.com/rafritts/veratheon/internal/mcp/note"
	"github.com/rafritts/veratheon/internal/store"
)

const (
	conventionInlineBytes = note.ConventionInlineBytes
	conventionsInlineMax  = 3000
)

func writeConventions(ctx context.Context, conn *sql.Conn, line func(string, ...any)) (int, error) {
	notes, total, err := store.NotesUnder(ctx, conn, libraryFolder, maxConventions)
	if err != nil {
		return 0, err
	}
	if total == 0 {
		line("\nConventions (%s): none written yet. Any note written under %s becomes a Convention shown in every briefing (inline up to %s).",
			libraryFolder, libraryFolder, answer.Size(conventionInlineBytes))
		return 0, nil
	}
	line("\nConventions (%s, %d): how this workspace is run. Read them first; they win over the guide.", libraryFolder, total)
	room := conventionsInlineMax
	for _, n := range notes {
		head := "  " + n.Path
		if n.Title != "" {
			head += "  " + n.Title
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
