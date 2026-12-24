package store

import (
	"context"
	"database/sql"
	"time"

	"github.com/rafritts/veratheon/internal/obs"
)

// Principal is one row of v_principals (tyrant or human).
type Principal struct {
	ID        string
	Name      string
	Kind      Kind
	CreatedAt time.Time
}

const principalCols = `id, name, kind, created_at`

func scanPrincipal(row interface{ Scan(...any) error }) (Principal, error) {
	var p Principal
	var created string
	if err := row.Scan(&p.ID, &p.Name, &p.Kind, &created); err != nil {
		return Principal{}, err
	}
	var err error
	if p.CreatedAt, err = ParseTime(created); err != nil {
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

// InsertPrincipal adds a principal.
func InsertPrincipal(ctx context.Context, conn *sql.Conn, p Principal) error {
	_, err := conn.ExecContext(ctx,
		`INSERT INTO v_principals (`+principalCols+`) VALUES (?, ?, ?, ?)`,
		p.ID, p.Name, string(p.Kind), FormatTime(p.CreatedAt))
	if err != nil {
		return obs.E(obs.Internal, "insert principal", err)
	}
	return nil
}

// EnsurePrincipal guarantees a principal row exists for id/name/kind.
func EnsurePrincipal(ctx context.Context, conn *sql.Conn, id, name string, kind Kind, now time.Time) (Principal, error) {
	p, err := PrincipalByID(ctx, conn, id)
	if err == nil {
		return p, nil
	}
	if obs.CodeOf(err) != obs.NotFound {
		return Principal{}, err
	}
	p = Principal{ID: id, Name: name, Kind: kind, CreatedAt: now}
	return p, InsertPrincipal(ctx, conn, p)
}

// EnsureHuman records a human principal if not already present.
func EnsureHuman(ctx context.Context, conn *sql.Conn, id string, now time.Time) (Principal, error) {
	if id == "" {
		id = HumanID
	}
	name := HumanName
	if id != HumanID {
		name = id
	}
	return EnsurePrincipal(ctx, conn, id, name, KindHuman, now)
}
