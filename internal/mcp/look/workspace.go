package look

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/grants"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/grantcheck"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/locate"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/note"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/refs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// workspace is look with no target: who the caller is, where its own work
// goes, the areas with what it holds in each, and what changed since it
// last called.
func (v *viewer) workspace(ctx context.Context) (answer.Answer, error) {
	tx := v.tx
	var b strings.Builder
	b.WriteString("look: the workspace\n  " + whoYouAre(tx.Caller))
	home := tx.Caller.HomeFolder()
	if home != "" {
		mine, _, err := v.under(home)
		if err != nil {
			return answer.Answer{}, err
		}
		fmt.Fprintf(&b, "\n  your home folder: %s · %s · a note written without a path lands here", home, answer.Count(len(mine), "note"))
	}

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
		hidden := c.hidden
		if shown == MaxItems {
			continue
		}
		shown++
		pl, err := locate.Path(ctx, tx, v.people, a.Folder)
		if err != nil {
			return answer.Answer{}, err
		}
		words := c.words()
		if isWorkFolder(a.Folder) {
			if words, err = v.workWords(ctx, a); err != nil {
				return answer.Answer{}, err
			}
		}
		fmt.Fprintf(&b, "\n    %s%s · %s", answer.Pad(a.Folder, min(width, 30)+1), "area "+a.Name, words)
		if hidden > 0 {
			fmt.Fprintf(&b, " (+%d you hold no Grant to read)", hidden)
		}
		fmt.Fprintf(&b, " · custodian %s · you hold %s · %s", pl.Custodian, held(tx, a), answer.Clip(a.Purpose, 70))
	}
	if shown < len(live) {
		fmt.Fprintf(&b, "\n  covered: %d of %d areas · the rest by name: look at=<area>", shown, len(live))
	}
	all, _, err := v.under("")
	if err != nil {
		return answer.Answer{}, err
	}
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
		fmt.Fprintf(&b, "\n  %s the workspace's Conventions: %s, read by every bot · look at=%s",
			note.ConventionsFolder, answer.Count(conventions, "note"), note.ConventionsFolder)
	}
	if outside > 0 {
		fmt.Fprintf(&b, "\n  outside every area: %s you can read · note op=list folder=/", answer.Count(outside, "note"))
	}
	if tx.Caller.Kind.Agent() {
		b.WriteString("\n  " + v.whoElse())
	}
	if changed, err := v.sinceLastCall(ctx, all); err != nil {
		return answer.Answer{}, err
	} else if changed != "" {
		b.WriteString("\n  " + changed)
	}
	tx.Count(obs.Counts{RowsReturned: int64(shown)})

	a := answer.Answer{Body: b.String()}
	if home != "" {
		a.Next = append(a.Next, answer.C("look", "", "at", home))
	}
	for _, ar := range live {
		if len(a.Next) >= 3 {
			break
		}
		if ar.Folder != store.AreaHome+"/" && ar.Folder != store.AreaGuests+"/" && !isWorkFolder(ar.Folder) {
			a.Next = append(a.Next, answer.C("look", "", "at", ar.Folder))
		}
	}
	if home != "" {
		a.Next = append(a.Next, answer.C("note", "write", "title", "…", "body", "…"))
	}
	return a, nil
}

func whoYouAre(c workspace.Caller) string {
	if c.ID == workspace.DeveloperCaller.ID {
		// Ranked like the human so it may read everything, but not the
		// human: it holds nothing here and leaves nothing behind.
		return "you are a Veratheon developer, reading: you hold no Grants of your own here, and what you read leaves no trace in the file"
	}
	if c.Kind == store.KindHuman {
		return "you are the human, above every rank"
	}
	if !c.Kind.Agent() {
		return "you are " + c.Name + ", with the human's reach"
	}
	is := refs.Target{What: refs.Principal, Principal: store.Principal{Kind: c.Kind, Rank: c.Rank}}.Is()
	s := fmt.Sprintf("you are %s, %s", c.Name, article(is))
	if len(c.Groups) > 0 {
		s += " · groups: " + strings.Join(sortedCopy(c.Groups), ", ")
	} else {
		s += " · in no group"
	}
	return s
}

func article(s string) string {
	if s != "" && strings.ContainsRune("aeiouAEIOU", rune(s[0])) {
		return "an " + s
	}
	return "a " + s
}

func sortedCopy(s []string) []string {
	out := append([]string(nil), s...)
	sort.Strings(out)
	return out
}

// held says what the caller can do in an area's folder and by what: a
// Grant (or custody, or a home folder), and what its rank adds beyond
// that, which is recorded as an override when used, as a change's
// by rank: line says.
func held(tx *workspace.Tx, a store.Area) string {
	d, err := tx.Decide(grants.Manage, grants.Folder(a.Folder))
	if err != nil {
		return "unknown"
	}
	have := ""
	if d.Held != grants.None {
		have = grantcheck.Have(d)
	}
	if d.Override {
		beyond := "read, write and manage"
		switch d.Held {
		case grants.Read:
			beyond = "write and manage"
		case grants.Write:
			beyond = "manage"
		}
		rank := beyond + " by your rank (each use recorded as an override)"
		if have == "" {
			return "no Grant; " + rank
		}
		return have + "; " + rank
	}
	if d.Held == grants.None {
		home := tx.Caller.HomeFolder()
		if home != "" && strings.HasPrefix(home, a.Folder) {
			return "write in your own folder only"
		}
		return "nothing"
	}
	return have
}

// sinceLastCall says what others changed, among notes the caller can read,
// since its last recorded call. Read rows reach the file with the next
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
		return fmt.Sprintf("since your last recorded call (%s): nothing you can read was changed by anyone else", answer.Ago(tx.Now, at)), nil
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
