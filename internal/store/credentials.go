package store

import (
	"context"
	"database/sql"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

// Credential is one row of v_credentials: a PAT, by its hash.
type Credential struct {
	Hash        string
	PrincipalID string
	CreatedAt   time.Time
	LapsesAt    time.Time // zero: lasts until its holder is evicted
	Replaced    bool      // a newer PAT was issued for the same principal
}

// Lapsed reports whether the PAT has run out at now.
func (c Credential) Lapsed(now time.Time) bool {
	return !c.LapsesAt.IsZero() && !now.Before(c.LapsesAt)
}

// InsertCredential stores a new PAT's hash.
func InsertCredential(ctx context.Context, conn *sql.Conn, c Credential) error {
	state := "active"
	if c.Replaced {
		state = "replaced"
	}
	_, err := conn.ExecContext(ctx,
		`INSERT INTO v_credentials (hash, principal_id, created_at, lapses_at, state) VALUES (?, ?, ?, ?, ?)`,
		c.Hash, c.PrincipalID, FormatTime(c.CreatedAt), nullTime(c.LapsesAt), state)
	if err != nil {
		return obs.E(obs.Internal, "insert credential", err)
	}
	return nil
}

// CredentialByHash returns obs.NotFound for a PAT this file does not know.
func CredentialByHash(ctx context.Context, conn *sql.Conn, hash string) (Credential, error) {
	var c Credential
	var created, state string
	var lapses sql.NullString
	err := conn.QueryRowContext(ctx,
		`SELECT hash, principal_id, created_at, lapses_at, state FROM v_credentials WHERE hash = ?`, hash).
		Scan(&c.Hash, &c.PrincipalID, &created, &lapses, &state)
	if err != nil {
		return Credential{}, notFound(err, "read credential")
	}
	c.Replaced = state == "replaced"
	if c.CreatedAt, err = ParseTime(created); err != nil {
		return Credential{}, err
	}
	if c.LapsesAt, err = parseNullTime(lapses); err != nil {
		return Credential{}, err
	}
	return c, nil
}

// ReplaceCredentials marks every PAT of a principal replaced, for when a
// bot that lost its PAT is given a new one.
func ReplaceCredentials(ctx context.Context, conn *sql.Conn, principalID string) error {
	_, err := conn.ExecContext(ctx,
		`UPDATE v_credentials SET state = 'replaced' WHERE principal_id = ? AND state = 'active'`, principalID)
	if err != nil {
		return obs.E(obs.Internal, "replace credentials", err)
	}
	return nil
}
