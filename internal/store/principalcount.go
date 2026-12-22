package store

import (
	"context"
	"database/sql"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

// CountPrincipals counts the principals not evicted, by kind: what a plan's
// caps on bots and humans are measured against.
func CountPrincipals(ctx context.Context, conn *sql.Conn) (map[Kind]int, error) {
	rows, err := conn.QueryContext(ctx, `SELECT kind, count(*) FROM v_principals WHERE state = 'active' GROUP BY kind`)
	if err != nil {
		return nil, obs.E(obs.Internal, "count principals", err)
	}
	defer rows.Close()
	out := map[Kind]int{}
	for rows.Next() {
		var k Kind
		var n int
		if err := rows.Scan(&k, &n); err != nil {
			return nil, obs.E(obs.Internal, "count principals", err)
		}
		out[k] = n
	}
	if err := rows.Err(); err != nil {
		return nil, obs.E(obs.Internal, "count principals", err)
	}
	return out, nil
}
