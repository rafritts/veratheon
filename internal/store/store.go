// Package store is typed access to Veratheon's own tables inside a
// workspace file (VERATHEON_APP.md section 9): small functions over a
// *sql.Conn that a checkout or a read hands in. No ORM, no repository.
//
// Every function here works inside whatever transaction the caller has
// open; none begins or ends one, except Migrate, which uses a savepoint.
package store

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"strings"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

// Kind is what a principal is.
type Kind string

const (
	KindBot   Kind = "bot"   // a team bot, with a rank
	KindGuest Kind = "guest" // an agent with a PAT and no rank
	KindHuman Kind = "human"
	// KindSupport is veratheon-support: a maintainer of Veratheon changing
	// this workspace with a checked-out support token. Rank human.
	KindSupport Kind = "support"
	// KindService is veratheon-service: the service itself, writing its
	// support records into Veratheon's own workspace. Rank human.
	KindService Kind = "service"
	// KindVisitor is anyone reading a public workspace through the website.
	// It is a caller, never a principal: no row of any file has it.
	KindVisitor Kind = "visitor"
)

// Agent reports whether the principal is a bot or a guest: one that holds
// a PAT, counts toward the plan's cap on bots, and can be named in a Grant,
// a group, custody or an eviction. The human and Veratheon's own principals
// are not agents.
func (k Kind) Agent() bool { return k == KindBot || k == KindGuest }

// Veratheon's own principals have fixed ids and reserved names, the same
// in every workspace. No bot or guest may take either name.
const (
	SupportName = "veratheon-support"
	ServiceName = "veratheon-service"
)

// Reserved reports whether a name belongs to one of Veratheon's own
// principals, compared without case as v_principals.name is.
func Reserved(name string) bool {
	return strings.EqualFold(name, SupportName) || strings.EqualFold(name, ServiceName)
}

// Rank is a principal's level in the hierarchy.
type Rank string

const (
	RankNone         Rank = "none" // a guest
	RankWorking      Rank = "working"
	RankLibrarian    Rank = "librarian"
	RankChiefOfStaff Rank = "chief_of_staff"
	RankHuman        Rank = "human" // above every rank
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
