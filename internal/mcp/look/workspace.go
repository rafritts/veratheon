package look

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/rafritts/veratheon/internal/mcp/answer"
	"github.com/rafritts/veratheon/internal/mcp/note"
	"github.com/rafritts/veratheon/internal/obs"
	"github.com/rafritts/veratheon/internal/store"
	"github.com/rafritts/veratheon/internal/workspace"
)

// workspace is look with no target: who the caller is, the areas and what
// each holds, and what changed since the caller's last recorded call.
func (v *viewer) workspace(ctx context.Context) (answer.Answer, error) {
	tx := v.tx
	var b strings.Builder
	b.WriteString("look: the workspace\n  " + whoYouAre(tx.Caller))

	areas, err := store.Areas(ctx, tx.Conn)
	if err != nil {
		return answer.Answer{}, err
	}
	var live []store.Area
	for _, a := range areas {
		if !a.Archived {
			live = append(live, a)
		}
	}
	fmt.Fprintf(&b, "\n  areas (%d):", len(live))
	width := 0
	for _, a := range live {
		width = max(width, len([]rune(a.Folder)))
	}
	inArea := map[string]bool{}
	shown := 0
	for _, a := range live {
		c, err := v.contents(ctx, a.Folder, &a)
		if err != nil {
			return answer.Answer{}, err
		}
		for _, n := range c.things {
			if n.kind == "note" {
				inArea[n.path] = true
			}
		}
		if shown == MaxItems {
			continue
		}
		shown++
		words := c.words()
		if isWorkFolder(a.Folder) {
			if words, err = v.workWords(ctx, a); err != nil {
				return answer.Answer{}, err
			}
		}
		fmt.Fprintf(&b, "\n    %s%s · %s · %s", answer.Pad(a.Folder, min(width, 30)+1), "area "+a.Name, words, answer.Clip(a.Purpose, 70))
	}
	if shown < len(live) {
		fmt.Fprintf(&b, "\n  covered: %d of %d areas · the rest by name: look at=<area>", shown, len(live))
	}
	all := v.under("")
	conventions, outside := 0, 0
	for _, n := range all {
		switch {
		case inArea[n.Path]:
		case strings.HasPrefix(n.Path, note.ConventionsFolder):
			conventions++
		default:
			outside++
		}
	}
	if conventions > 0 {
		fmt.Fprintf(&b, "\n  %s the workspace's Conventions: %s · look at=%s",
			note.ConventionsFolder, answer.Count(conventions, "note"), note.ConventionsFolder)
	}
	if outside > 0 {
		fmt.Fprintf(&b, "\n  outside every area: %s · note op=list folder=/", answer.Count(outside, "note"))
	}
	if changed, err := v.sinceLastCall(ctx, all); err != nil {
		return answer.Answer{}, err
	} else if changed != "" {
		b.WriteString("\n  " + changed)
	}
	tx.Count(obs.Counts{RowsReturned: int64(shown)})

	a := answer.Answer{Body: b.String()}
	for _, ar := range live {
		if len(a.Next) >= 3 {
			break
		}
		if !isWorkFolder(ar.Folder) {
			a.Next = append(a.Next, answer.C("look", "", "at", ar.Folder))
		}
	}
	a.Next = append(a.Next, answer.C("note", "write", "path", "general/…", "body", "…"))
	return a, nil
}

func whoYouAre(c workspace.Caller) string {
	if c.Kind == store.KindHuman {
		return fmt.Sprintf("you are %s, the human", c.Name)
	}
	return fmt.Sprintf("you are %s, the workspace agent", c.Name)
}

// sinceLastCall says what was changed by the other principal since the
// caller's last recorded call. Read rows reach the file with the next
// write, so "last recorded" is said rather than implied to be exact.
func (v *viewer) sinceLastCall(ctx context.Context, seen []store.NoteInfo) (string, error) {
	tx := v.tx
	if !tx.Caller.Known() {
		return "", nil
	}
	at, ok, err := store.LastCallBefore(ctx, tx.Conn, tx.Caller.ID, tx.Now)
	if err != nil || !ok {
		return "", err
	}
	var changed []store.NoteInfo
	for _, n := range seen {
		if n.UpdatedAt.After(at) && n.Author != tx.Caller.ID {
			changed = append(changed, n)
		}
	}
	if len(changed) == 0 {
		return fmt.Sprintf("since your last recorded call (%s): nothing was changed by anyone else", answer.Ago(tx.Now, at)), nil
	}
	sort.Slice(changed, func(i, j int) bool {
		return newer(thing{path: changed[i].Path, updated: changed[i].UpdatedAt}, thing{path: changed[j].Path, updated: changed[j].UpdatedAt})
	})
	var paths []string
	for i, n := range changed {
		if i == 3 {
			paths = append(paths, fmt.Sprintf("and %d more", len(changed)-3))
			break
		}
		paths = append(paths, n.Path)
	}
	return fmt.Sprintf("since your last recorded call (%s): %s changed by others: %s", answer.Ago(tx.Now, at), answer.Count(len(changed), "note"), strings.Join(paths, ", ")), nil
}
