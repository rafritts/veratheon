package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

// Code is what an unused one-time code will make (a row of v_codes). The
// code's hash and workspace id are also in Supabase, which is where a
// presented code is looked up and marked used.
type Code struct {
	Hash      string
	Makes     Rank // RankChiefOfStaff, RankLibrarian, RankWorking, or RankNone for a guest
	Groups    []string
	Grants    []CodeGrant
	Purpose   string
	Told      Told   // for a librarian's code: what the human said, passed on
	Replaces  string // the principal whose PAT the new one replaces; "" for a new principal
	MadeBy    string // "" when made before anyone was recorded
	CreatedAt time.Time
	LapsesAt  time.Time
}

// CodeGrant is a Grant the code makes to the new bot by name.
type CodeGrant struct {
	Level  string `json:"level"`
	OnKind string `json:"on_kind"`
	Target string `json:"target"`
}

func makesColumn(r Rank) string {
	if r == RankNone {
		return "guest"
	}
	return string(r)
}

// InsertCode records what a new code will make.
func InsertCode(ctx context.Context, conn *sql.Conn, c Code) error {
	groups, err := json.Marshal(nonNil(c.Groups))
	if err != nil {
		return obs.E(obs.Internal, "encode code groups", err)
	}
	grants, err := json.Marshal(nonNilGrants(c.Grants))
	if err != nil {
		return obs.E(obs.Internal, "encode code Grants", err)
	}
	told, err := json.Marshal(c.Told)
	if err != nil {
		return obs.E(obs.Internal, "encode what a code passes on", err)
	}
	_, err = conn.ExecContext(ctx,
		`INSERT INTO v_codes (hash, makes, groups_json, grants_json, purpose, told_json, replaces, made_by, created_at, lapses_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		c.Hash, makesColumn(c.Makes), string(groups), string(grants), c.Purpose, string(told),
		nullString(c.Replaces), nullString(c.MadeBy), FormatTime(c.CreatedAt), FormatTime(c.LapsesAt))
	if err != nil {
		return obs.E(obs.Internal, "insert code", err)
	}
	return nil
}

// TakeCode reads and removes the row for a code being redeemed. It returns
// obs.NotFound when the file has no such code, and obs.CodeExpired, with the
// code, when the row is there but lapsed at now.
func TakeCode(ctx context.Context, conn *sql.Conn, hash string, now time.Time) (Code, error) {
	var c Code
	var makes, groups, grants, told, created, lapses string
	var replaces, madeBy sql.NullString
	err := conn.QueryRowContext(ctx,
		`SELECT hash, makes, groups_json, grants_json, purpose, told_json, replaces, made_by, created_at, lapses_at
		 FROM v_codes WHERE hash = ?`, hash).
		Scan(&c.Hash, &makes, &groups, &grants, &c.Purpose, &told, &replaces, &madeBy, &created, &lapses)
	if err != nil {
		return Code{}, notFound(err, "read code")
	}
	if _, err := conn.ExecContext(ctx, `DELETE FROM v_codes WHERE hash = ?`, hash); err != nil {
		return Code{}, obs.E(obs.Internal, "remove redeemed code", err)
	}
	c.Makes = Rank(makes)
	if makes == "guest" {
		c.Makes = RankNone
	}
	c.Replaces, c.MadeBy = replaces.String, madeBy.String
	if err := json.Unmarshal([]byte(groups), &c.Groups); err != nil {
		return Code{}, obs.E(obs.Internal, "decode code groups", err)
	}
	if err := json.Unmarshal([]byte(grants), &c.Grants); err != nil {
		return Code{}, obs.E(obs.Internal, "decode code Grants", err)
	}
	if err := json.Unmarshal([]byte(told), &c.Told); err != nil {
		return Code{}, obs.E(obs.Internal, "decode what a code passes on", err)
	}
	if c.CreatedAt, err = ParseTime(created); err != nil {
		return Code{}, err
	}
	if c.LapsesAt, err = ParseTime(lapses); err != nil {
		return Code{}, err
	}
	if !now.Before(c.LapsesAt) {
		return c, obs.E(obs.CodeExpired, "code lapsed before it was redeemed", nil)
	}
	return c, nil
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

func nonNilGrants(g []CodeGrant) []CodeGrant {
	if g == nil {
		return []CodeGrant{}
	}
	return g
}
