package store

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

// Told is what the human said, passed on word for word when a librarian is
// appointed: how Grants should be handled, and what is needed straight
// away. Either may be empty.
type Told struct {
	GrantsAnswer string `json:"grants_answer,omitempty"`
	NeededNow    string `json:"needed_now,omitempty"`
}

// Empty reports whether nothing was passed on.
func (t Told) Empty() bool { return t.GrantsAnswer == "" && t.NeededNow == "" }

// Handoff is what a librarian was told on arrival, by whom and when.
type Handoff struct {
	Told
	By string
	At time.Time
}

// InsertHandoff keeps what the librarian was told when it redeemed its code.
func InsertHandoff(ctx context.Context, conn *sql.Conn, principalID string, h Handoff) error {
	_, err := conn.ExecContext(ctx,
		`INSERT OR REPLACE INTO v_handoffs (principal_id, grants_answer, needed_now, told_by, told_at) VALUES (?, ?, ?, ?, ?)`,
		principalID, h.GrantsAnswer, h.NeededNow, nullString(h.By), FormatTime(h.At))
	if err != nil {
		return obs.E(obs.Internal, "insert a librarian's hand-off", err)
	}
	return nil
}

// HandoffOf is what a principal was told on arrival; found is false when
// nothing was passed on.
func HandoffOf(ctx context.Context, conn *sql.Conn, principalID string) (Handoff, bool, error) {
	var h Handoff
	var by sql.NullString
	var at string
	err := conn.QueryRowContext(ctx,
		`SELECT grants_answer, needed_now, told_by, told_at FROM v_handoffs WHERE principal_id = ?`, principalID).
		Scan(&h.GrantsAnswer, &h.NeededNow, &by, &at)
	if errors.Is(err, sql.ErrNoRows) {
		return Handoff{}, false, nil
	}
	if err != nil {
		return Handoff{}, false, obs.E(obs.Internal, "read a librarian's hand-off", err)
	}
	h.By = by.String
	if h.At, err = ParseTime(at); err != nil {
		return Handoff{}, false, err
	}
	return h, true, nil
}
