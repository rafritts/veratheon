package watch

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/roster"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// maxStructureLines is how many changes to the structure an answer shows
// one by one.
const maxStructureLines = 8

// structChange is one row of v_structure_changes in a window.
type structChange struct {
	at                               time.Time
	who, kind, target, from, to, why string
}

// structureIn reads the changes to the structure in a window, oldest
// first, and narrows them to one bot when f names one.
func structureIn(ctx context.Context, tx *workspace.Tx, f filter) ([]structChange, error) {
	c := windowCond(f, "at")
	if f.bot != nil {
		c.add("principal_id = ?", f.bot.ID)
	}
	if f.members != nil {
		c.in("principal_id", f.members)
	}
	rows, err := tx.Conn.QueryContext(ctx,
		`SELECT at, coalesce(principal_id, ''), kind, target, before, after, why FROM v_structure_changes`+c.where()+` ORDER BY at, id`, c.args...)
	if err != nil {
		return nil, obs.E(obs.Internal, "list structure changes", err)
	}
	defer rows.Close()
	var out []structChange
	for rows.Next() {
		var s structChange
		var at string
		if err := rows.Scan(&at, &s.who, &s.kind, &s.target, &s.from, &s.to, &s.why); err != nil {
			return nil, obs.E(obs.Internal, "read structure change", err)
		}
		if s.at, err = store.ParseTime(at); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// line is one change as a bot reads it: "grant group crew on area ops:
// (none) → read · keeper, 1 hour ago", "area ops: (none) → …".
func (s structChange) line(people *roster.People, now time.Time) string {
	from, to := s.from, s.to
	if from == "" {
		from = "(none)"
	}
	if to == "" {
		to = "(removed)"
	}
	what := s.target
	if !strings.HasPrefix(strings.ToLower(what), s.kind+" ") {
		what = s.kind + " " + what
	}
	out := fmt.Sprintf("%s: %s → %s · %s, %s", what, clipTo(from, 60), clipTo(to, 60), nameOf(people, s.who), ago(now, s.at))
	if s.why != "" {
		out += " · why: " + clipTo(s.why, 80)
	}
	return out
}

// byKind is "grant 2, membership 1": how many changes of each kind.
func byKind(cs []structChange) string {
	n := map[string]int{}
	var kinds []string
	for _, c := range cs {
		if n[c.kind] == 0 {
			kinds = append(kinds, c.kind)
		}
		n[c.kind]++
	}
	sort.Strings(kinds)
	parts := make([]string, len(kinds))
	for i, k := range kinds {
		parts[i] = fmt.Sprintf("%s %d", k, n[k])
	}
	return strings.Join(parts, ", ")
}

func clipTo(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}
