package record

import (
	"context"
	"sort"
	"strings"
	"time"

	"github.com/rafritts/veratheon/internal/mcp/answer"
	"github.com/rafritts/veratheon/internal/store"
	"github.com/rafritts/veratheon/internal/workspace"
)

// recentWindow is how far back the recent: line looks.
const recentWindow = 5 * time.Minute

// generalPrefix is the table prefix of the seeded general area.
const generalPrefix = store.AreaGeneral + "_"

// session is what one call of the record verb carries: the transaction, the
// workspace's areas, and a cache of principal names.
type session struct {
	tx    *workspace.Tx
	areas []store.Area
	names map[string]string
}

func newSession(ctx context.Context, tx *workspace.Tx) (*session, error) {
	areas, err := store.Areas(ctx, tx.Conn)
	if err != nil {
		return nil, err
	}
	return &session{tx: tx, areas: areas, names: map[string]string{}}, nil
}

// name is a principal's name as a bot reads it; "you" for the caller.
func (s *session) name(ctx context.Context, id string) string {
	if id == "" {
		return "someone unrecorded"
	}
	if id == s.tx.Caller.ID {
		return "you"
	}
	if n, ok := s.names[id]; ok {
		return n
	}
	n := "someone unrecorded"
	if p, err := store.PrincipalByID(ctx, s.tx.Conn, id); err == nil {
		n = p.Name
	}
	s.names[id] = n
	return n
}

// areaOf is the active area whose table prefix covers table, longest prefix
// first.
func (s *session) areaOf(table string) (store.Area, bool) {
	var best store.Area
	found := false
	for _, ar := range s.areas {
		if ar.Archived || ar.TablePrefix == "" || !strings.HasPrefix(table, ar.TablePrefix) {
			continue
		}
		if !found || len(ar.TablePrefix) > len(best.TablePrefix) {
			best, found = ar, true
		}
	}
	return best, found
}

// placed reports whether a table name falls under an active area's prefix.
func (s *session) placed(table string) bool {
	_, ok := s.areaOf(table)
	return ok
}

// activeAreas returns non-archived areas in name order.
func (s *session) activeAreas() []store.Area {
	out := make([]store.Area, 0, len(s.areas))
	for _, ar := range s.areas {
		if !ar.Archived {
			out = append(out, ar)
		}
	}
	return out
}

// tablePrefixes are the prefixes of active areas that hold tables, sorted
// with general_ last (as the fallback).
func (s *session) tablePrefixes() []string {
	var out []string
	for _, ar := range s.areas {
		if ar.Archived || ar.TablePrefix == "" {
			continue
		}
		out = append(out, ar.TablePrefix)
	}
	sort.Slice(out, func(i, j int) bool {
		gi, gj := out[i] == generalPrefix, out[j] == generalPrefix
		if gi != gj {
			return gj
		}
		return out[i] < out[j]
	})
	return out
}

// where is "area finance" or "no area" for a table.
func (s *session) where(table string) string {
	if a, ok := s.areaOf(table); ok {
		return "area " + a.Name
	}
	return "no area"
}

// landing is the dry run's line for a table a call would create or rename
// into: the area it would land in.
func (s *session) landing(table string) string {
	where := "no area"
	if a, ok := s.areaOf(table); ok {
		where = "area " + a.Name + " (tables named " + a.TablePrefix + "…)"
	}
	return table + " would land in " + where
}

// whereAll is where for up to three tables.
func (s *session) whereAll(tables []string) string {
	if len(tables) == 1 {
		return s.where(tables[0])
	}
	var parts []string
	for i, t := range tables {
		if i == 3 {
			parts = append(parts, "and "+plural(len(tables)-3, "more table"))
			break
		}
		parts = append(parts, t+": "+s.where(t))
	}
	return strings.Join(parts, "; ")
}

// recent says who else changed these tables in the last five minutes.
func (s *session) recent(ctx context.Context, tables []string) (string, error) {
	var parts []string
	for _, t := range tables {
		list, err := store.RecentChangers(ctx, s.tx.Conn, t, s.tx.Caller.ID, s.tx.Now.Add(-recentWindow))
		if err != nil {
			return "", err
		}
		for _, c := range list {
			parts = append(parts, s.name(ctx, c.PrincipalID)+" changed "+plural(c.Rows, "row")+" of "+t+" "+answer.Ago(s.tx.Now, c.At))
		}
	}
	if len(parts) > 3 {
		parts = parts[:3]
	}
	return strings.Join(parts, " · "), nil
}
