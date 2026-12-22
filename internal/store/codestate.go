package store

import (
	"context"
	"database/sql"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

// DropCodesReplacing removes unused codes that would give a principal a new
// PAT, for when it is evicted.
func DropCodesReplacing(ctx context.Context, conn *sql.Conn, principalID string) error {
	if _, err := conn.ExecContext(ctx, `DELETE FROM v_codes WHERE replaces = ?`, principalID); err != nil {
		return obs.E(obs.Internal, "drop codes for an evicted principal", err)
	}
	return nil
}

// LiveCodes counts unused codes that make a rank (RankNone: a guest) and
// have not lapsed at now.
func LiveCodes(ctx context.Context, conn *sql.Conn, makes Rank, now time.Time) (int, error) {
	var n int
	err := conn.QueryRowContext(ctx, `SELECT count(*) FROM v_codes WHERE makes = ? AND lapses_at > ?`,
		makesColumn(makes), FormatTime(now)).Scan(&n)
	if err != nil {
		return 0, obs.E(obs.Internal, "count live codes", err)
	}
	return n, nil
}
