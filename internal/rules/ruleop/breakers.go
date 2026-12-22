package ruleop

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/note"
	"github.com/rafritts/veratheon-tyrant/internal/refs"
	"github.com/rafritts/veratheon-tyrant/internal/rules"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// Bounds on the scan of existing notes when a Rule is added.
const (
	maxScanned = 2000
	maxShown   = 5
)

// breakers is what checking a new Rule against the notes already stored
// found. Nothing is changed or refused: it is reported.
type breakers struct {
	folder  string
	scanned int
	total   int // notes under the folder, scanned or not
	broken  []rules.Result
	paths   []string // of broken, in step
}

// scan checks r against every live note it would cover.
func scan(ctx context.Context, tx *workspace.Tx, r rules.Rule, areas []rules.Area) (breakers, error) {
	b := breakers{folder: folderOf(r.On, areas)}
	if b.folder == "" {
		return b, nil
	}
	infos, err := store.NoteInfosUnder(ctx, tx.Conn, b.folder)
	if err != nil {
		return b, err
	}
	b.total = len(infos)
	rs := &refs.Resolver{Conn: tx.Conn}
	for _, info := range infos {
		if b.scanned == maxScanned {
			break
		}
		b.scanned++
		n, err := store.NoteByPath(ctx, tx.Conn, info.Path)
		if err != nil {
			return b, err
		}
		var found []refs.Target
		if r.Kind == rules.RefsResolve {
			for _, ref := range refs.Parse(n.Body) {
				t, err := rs.Resolve(ctx, ref)
				if err != nil {
					return b, err
				}
				if !t.Prose() {
					found = append(found, t)
				}
			}
		}
		sources := 0
		if r.Kind == rules.Sources {
			if sources, err = store.CountLinksFrom(ctx, tx.Conn, "note", strconv.FormatInt(n.ID, 10)); err != nil {
				return b, err
			}
		}
		for _, res := range rules.BrokenOnes(rules.Check([]rules.Rule{r}, areas, note.RuleItem(n, found, sources))) {
			b.broken = append(b.broken, res)
			b.paths = append(b.paths, n.Path)
		}
	}
	return b, nil
}

// folderOf is the folder whose notes a Rule covers; "" for a table.
func folderOf(on rules.On, areas []rules.Area) string {
	switch on.Kind {
	case rules.OnFolder:
		return on.Name
	case rules.OnArea:
		for _, a := range areas {
			if a.Name == on.Name {
				return a.Folder
			}
		}
	}
	return ""
}

// finding is the checked: line for existing notes.
func (b breakers) finding() string {
	switch {
	case b.total == 0:
		return "no notes under " + b.folder + " yet"
	}
	s := fmt.Sprintf("%s under %s, %d would break it", answer.Count(b.total, "note"), b.folder, len(b.broken))
	if b.scanned < b.total {
		s = fmt.Sprintf("%s under %s; the first %d checked, %d of them would break it", answer.Count(b.total, "note"), b.folder, b.scanned, len(b.broken))
	}
	if len(b.broken) > 0 {
		s += " (listed above); they are not changed or refused, but their next write must satisfy it or declare"
	}
	return s
}

// list names the first few notes that would break the Rule, and why.
func (b breakers) list() string {
	if len(b.broken) == 0 {
		return ""
	}
	var s strings.Builder
	fmt.Fprintf(&s, "existing notes that would break it: %d", len(b.broken))
	for i, res := range b.broken {
		if i == maxShown {
			fmt.Fprintf(&s, "\n  … %d more", len(b.broken)-maxShown)
			break
		}
		fmt.Fprintf(&s, "\n  %s: %s", b.paths[i], res.Wrong)
	}
	return s.String()
}
