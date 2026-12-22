package store

import (
	"context"
	"database/sql"
	"strconv"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

// Principal is one row of v_principals.
type Principal struct {
	ID        string
	Name      string
	Kind      Kind
	Rank      Rank
	Describes string // what it says it is
	Purpose   string
	Evicted   bool
	CreatedAt time.Time
	EvictedAt time.Time // zero unless evicted
}

const principalCols = `id, name, kind, rank, describes, purpose, state, created_at, evicted_at`

func scanPrincipal(row interface{ Scan(...any) error }) (Principal, error) {
	var p Principal
	var state, created string
	var evicted sql.NullString
	if err := row.Scan(&p.ID, &p.Name, &p.Kind, &p.Rank, &p.Describes, &p.Purpose, &state, &created, &evicted); err != nil {
		return Principal{}, err
	}
	p.Evicted = state == "evicted"
	var err error
	if p.CreatedAt, err = ParseTime(created); err != nil {
		return Principal{}, err
	}
	if p.EvictedAt, err = parseNullTime(evicted); err != nil {
		return Principal{}, err
	}
	return p, nil
}

// PrincipalByID returns obs.NotFound when there is no such principal.
func PrincipalByID(ctx context.Context, conn *sql.Conn, id string) (Principal, error) {
	p, err := scanPrincipal(conn.QueryRowContext(ctx, `SELECT `+principalCols+` FROM v_principals WHERE id = ?`, id))
	if err != nil {
		return Principal{}, notFound(err, "read principal")
	}
	return p, nil
}

// PrincipalByName returns obs.NotFound when there is no such principal.
func PrincipalByName(ctx context.Context, conn *sql.Conn, name string) (Principal, error) {
	p, err := scanPrincipal(conn.QueryRowContext(ctx, `SELECT `+principalCols+` FROM v_principals WHERE name = ?`, name))
	if err != nil {
		return Principal{}, notFound(err, "read principal by name")
	}
	return p, nil
}

// InsertPrincipal adds a principal. The name must be free: see FreeName.
func InsertPrincipal(ctx context.Context, conn *sql.Conn, p Principal) error {
	state := "active"
	if p.Evicted {
		state = "evicted"
	}
	_, err := conn.ExecContext(ctx,
		`INSERT INTO v_principals (`+principalCols+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		p.ID, p.Name, string(p.Kind), string(p.Rank), p.Describes, p.Purpose, state,
		FormatTime(p.CreatedAt), nullTime(p.EvictedAt))
	if err != nil {
		return obs.E(obs.Internal, "insert principal", err)
	}
	return nil
}

// HasPrincipals reports whether anyone has ever been recorded in the file.
func HasPrincipals(ctx context.Context, conn *sql.Conn) (bool, error) {
	var n int
	if err := conn.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM v_principals)`).Scan(&n); err != nil {
		return false, obs.E(obs.Internal, "count principals", err)
	}
	return n == 1, nil
}

// FreeName returns base if no principal has it, else base-2, base-3, ….
// Names are compared without case, as the column is. The names of
// Veratheon's own principals are never free, whether or not this file has
// recorded them yet.
func FreeName(ctx context.Context, conn *sql.Conn, base string) (string, error) {
	for i := 1; ; i++ {
		name := base
		if i > 1 {
			name = base + "-" + strconv.Itoa(i)
		}
		if Reserved(name) {
			continue
		}
		var n int
		err := conn.QueryRowContext(ctx, `SELECT count(*) FROM v_principals WHERE name = ?`, name).Scan(&n)
		if err != nil {
			return "", obs.E(obs.Internal, "check principal name", err)
		}
		if n == 0 {
			return name, nil
		}
	}
}

// EnsureHuman records a human the first time they act in this workspace.
// Their id is their Supabase user id; nothing else about them is stored.
func EnsureHuman(ctx context.Context, conn *sql.Conn, id string, now time.Time) (Principal, error) {
	p, err := PrincipalByID(ctx, conn, id)
	if err == nil {
		if p.Kind != KindHuman {
			return Principal{}, obs.E(obs.Internal, "a human id belongs to a bot", nil)
		}
		return p, nil
	}
	if obs.CodeOf(err) != obs.NotFound {
		return Principal{}, err
	}
	name, err := FreeName(ctx, conn, "human")
	if err != nil {
		return Principal{}, err
	}
	p = Principal{ID: id, Name: name, Kind: KindHuman, Rank: RankHuman, Describes: "the human", CreatedAt: now}
	return p, InsertPrincipal(ctx, conn, p)
}

// EnsureStaff records one of Veratheon's own principals (KindSupport or
// KindService) the first time it changes this workspace. Its id and name
// are fixed; it never counts toward a plan's caps, so nothing is admitted.
func EnsureStaff(ctx context.Context, conn *sql.Conn, kind Kind, now time.Time) (Principal, error) {
	var id, describes string
	switch kind {
	case KindSupport:
		id, describes = SupportName, "Veratheon support, changing this workspace with a checked-out support token"
	case KindService:
		id, describes = ServiceName, "the Veratheon service, keeping its own records"
	default:
		return Principal{}, obs.E(obs.Internal, "ensure staff of a kind that is not staff", nil)
	}
	p, err := PrincipalByID(ctx, conn, id)
	if err == nil {
		if p.Kind != kind {
			return Principal{}, obs.E(obs.Internal, "a staff id belongs to another kind", nil)
		}
		return p, nil
	}
	if obs.CodeOf(err) != obs.NotFound {
		return Principal{}, err
	}
	p = Principal{ID: id, Name: id, Kind: kind, Rank: RankHuman, Describes: describes, CreatedAt: now}
	return p, InsertPrincipal(ctx, conn, p)
}

// Evict marks a principal evicted. What else eviction does (groups, Grants
// by name, custody) belongs to the op that evicts.
func Evict(ctx context.Context, conn *sql.Conn, id string, now time.Time) error {
	res, err := conn.ExecContext(ctx,
		`UPDATE v_principals SET state = 'evicted', evicted_at = ? WHERE id = ? AND kind IN ('bot', 'guest')`,
		FormatTime(now), id)
	if err != nil {
		return obs.E(obs.Internal, "evict principal", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return obs.E(obs.NotFound, "no bot or guest to evict", nil)
	}
	return nil
}
