package store

import (
	"context"
	"database/sql"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

// CallsOn counts a principal's logged calls since a time whose target is
// under folder (when folder is set) or is one of names. It answers "how
// often did this bot use what it is about to lose".
func CallsOn(ctx context.Context, conn *sql.Conn, principalID string, since time.Time, folder string, names []string) (int, error) {
	q := `SELECT count(*) FROM v_log WHERE principal_id = ? AND at >= ? AND outcome = 'ok' AND (0`
	args := []any{principalID, FormatTime(since)}
	if folder != "" {
		q += ` OR target LIKE ? ESCAPE '\'`
		args = append(args, escapeLike(folder)+"%")
	}
	for _, n := range names {
		q += ` OR target = ?`
		args = append(args, n)
	}
	var n int
	if err := conn.QueryRowContext(ctx, q+`)`, args...).Scan(&n); err != nil {
		return 0, obs.E(obs.Internal, "count calls on a target", err)
	}
	return n, nil
}
