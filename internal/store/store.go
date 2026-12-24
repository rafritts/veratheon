// Package store is typed access to Veratheon's own tables inside a
// workspace file: small functions over a *sql.Conn that a checkout or a
// read hands in. No ORM, no repository.
//
// Every function here works inside whatever transaction the caller has
// open; none begins or ends one, except Migrate, which uses a savepoint.
package store

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"time"

	"github.com/rafritts/veratheon/internal/obs"
)

// Kind is what a principal is: Tyrant (the single workspace agent) or the human owner.
type Kind string

const (
	KindAgent Kind = "agent"
	KindHuman Kind = "human"
)

// Built-in principal IDs and names seeded in every workspace.
const (
	TyrantID   = "tyrant"
	TyrantName = "tyrant"
	HumanID    = "human"
	HumanName  = "human"
)

// timeLayout is fixed-width so that stored times compare correctly as text.
const timeLayout = "2006-01-02T15:04:05.000Z"

// FormatTime is how every time is stored.
func FormatTime(t time.Time) string { return t.UTC().Format(timeLayout) }

// ParseTime reads a stored time.
func ParseTime(s string) (time.Time, error) {
	t, err := time.Parse(timeLayout, s)
	if err != nil {
		return time.Time{}, obs.E(obs.Internal, "parse stored time", err)
	}
	return t, nil
}

func nullTime(t time.Time) any {
	if t.IsZero() {
		return nil
	}
	return FormatTime(t)
}

func parseNullTime(s sql.NullString) (time.Time, error) {
	if !s.Valid {
		return time.Time{}, nil
	}
	return ParseTime(s.String)
}

func nullString(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// NewID makes a random id for a row made on this machine.
func NewID(prefix string) string {
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	return prefix + hex.EncodeToString(b)
}

func notFound(err error, msg string) error {
	if errors.Is(err, sql.ErrNoRows) {
		return obs.E(obs.NotFound, msg, nil)
	}
	return obs.E(obs.Internal, msg, err)
}
