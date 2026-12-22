package record

import (
	"context"
	"strings"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/grants"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/roster"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// recentWindow is how far back the recent: line looks.
const recentWindow = 5 * time.Minute

// session is what one call of the record verb knows about its caller.
type session struct {
	tx     *workspace.Tx
	access *grants.SQLAccess
	names  map[string]string
	people *roster.People // loaded on first use
}

func newSession(ctx context.Context, tx *workspace.Tx) (*session, error) {
	acc, err := grants.ResolveSQL(ctx, tx.Conn, who(tx))
	if err != nil {
		return nil, err
	}
	return &session{tx: tx, access: acc, names: map[string]string{}}, nil
}

func who(tx *workspace.Tx) grants.Who {
	c := tx.Caller
	return grants.Who{ID: c.ID, Name: c.Name, Kind: c.Kind, Rank: c.Rank, Groups: c.Groups}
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

// custodian names who answers for a table: its custodian, or who stands in.
func (s *session) custodian(ctx context.Context, table string) (string, error) {
	c, _, err := store.CustodyOfTable(ctx, s.tx.Conn, table)
	if err != nil {
		return "", err
	}
	return s.custodianNamed(ctx, c.Custodian)
}

// custodianNamed is roster.People.Custodian, the one wording, for a custody
// row naming id ("" for nobody).
func (s *session) custodianNamed(ctx context.Context, id string) (string, error) {
	if s.people == nil {
		p, err := roster.Load(ctx, s.tx)
		if err != nil {
			return "", err
		}
		s.people = p
	}
	return s.people.Custodian(s.tx, id), nil
}

// where is "area finance · custodian finance-bot" for a table.
func (s *session) where(ctx context.Context, table string) (string, error) {
	area := "no area"
	if a, ok := s.access.AreaOf(table); ok {
		area = "area " + a.Name
	}
	cust, err := s.custodian(ctx, table)
	if err != nil {
		return "", err
	}
	return area + " · custodian " + cust, nil
}

// readersOf says who else a table reaches and through which Grant, so a
// bot is never surprised that its new table is read by another group:
// "also read by group finance, through its read Grant on area finance".
func (s *session) readersOf(ctx context.Context, table string) (string, error) {
	reach, err := store.GrantsReachingTable(ctx, s.tx.Conn, table)
	if err != nil {
		return "", err
	}
	var parts []string
	for _, r := range reach {
		if r.Who == s.tx.Caller.Name {
			continue
		}
		on := "table " + r.Target
		if r.OnKind == "area" {
			on = "area " + r.Target
		}
		parts = append(parts, r.Who+", through its "+r.Level+" Grant on "+on)
	}
	if len(parts) == 0 {
		return "no one else holds a Grant that reaches it", nil
	}
	if len(parts) > 4 {
		parts = append(parts[:4], "and "+plural(len(parts)-4, "more Grant"))
	}
	return "also read by " + strings.Join(parts, "; "), nil
}

// landing is the dry run's line for a table a call would create or rename
// into: the area it would land in and who could read it as a result.
func (s *session) landing(ctx context.Context, table string) (string, error) {
	where := "no area"
	if a, ok := s.access.AreaOf(table); ok {
		where = "area " + a.Name + " (tables named " + a.TablePrefix + "…)"
		if a.Name == store.AreaGuests {
			where = "your guest tables"
		}
	}
	readers, err := s.readersOf(ctx, table)
	if err != nil {
		return "", err
	}
	return table + " would land in " + where + ", with you as its custodian; " + readers, nil
}

// whereAll is where for up to three tables.
func (s *session) whereAll(ctx context.Context, tables []string) (string, error) {
	return s.whereNow(ctx, tables, nil)
}

// whereNow is whereAll, taking a table that no longer exists from known.
func (s *session) whereNow(ctx context.Context, tables []string, known map[string]string) (string, error) {
	one := func(t string) (string, error) {
		if w, ok := known[t]; ok {
			if exists, err := store.TableExists(ctx, s.tx.Conn, t); err != nil || !exists {
				return w, err
			}
		}
		return s.where(ctx, t)
	}
	if len(tables) == 1 {
		return one(tables[0])
	}
	var parts []string
	for i, t := range tables {
		if i == 3 {
			parts = append(parts, "and "+plural(len(tables)-3, "more table"))
			break
		}
		w, err := one(t)
		if err != nil {
			return "", err
		}
		parts = append(parts, t+": "+w)
	}
	return strings.Join(parts, "; "), nil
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

// readable reports whether the caller may read a table, recording nothing.
func (s *session) readable(table string) bool { return s.access.CanRead(table) }

// may reports whether the caller could act at level on a table.
func (s *session) may(level grants.Level, table string) bool {
	switch level {
	case grants.Read:
		return s.access.CanRead(table)
	case grants.Write:
		return s.access.CanWrite(table)
	}
	return s.access.CanManage(table)
}

// overrides logs, for a caller allowed by rank alone, that rank was used:
// the design asks for such calls to be logged as overrides.
func (s *session) overrides(ctx context.Context, level grants.Level, tables []string) {
	if !s.access.ByRank() {
		return
	}
	for _, t := range tables {
		if held, _ := s.access.Held(t); held < level {
			if err := s.tx.Allow(level, grants.Table(t)); err != nil && !grantRefusal(err) {
				obs.Fail(ctx, "record an override by rank", err)
			}
		}
	}
}

func grantRefusal(err error) bool {
	switch obs.CodeOf(err) {
	case obs.NoReadGrant, obs.NoWriteGrant, obs.NoManageGrant:
		return true
	}
	return false
}
