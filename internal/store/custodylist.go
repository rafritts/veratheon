package store

import (
	"context"
	"database/sql"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

// AllCustody returns every custody row, folders first, by target. Custodian
// "" means the librarian.
func AllCustody(ctx context.Context, conn *sql.Conn) ([]Custody, error) {
	rows, err := conn.QueryContext(ctx, `SELECT kind, target, coalesce(custodian, '') FROM v_custody ORDER BY kind, target`)
	if err != nil {
		return nil, obs.E(obs.Internal, "list custody", err)
	}
	defer rows.Close()
	var out []Custody
	for rows.Next() {
		var c Custody
		if err := rows.Scan(&c.Kind, &c.Target, &c.Custodian); err != nil {
			return nil, obs.E(obs.Internal, "read custody", err)
		}
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		return nil, obs.E(obs.Internal, "list custody", err)
	}
	return out, nil
}

// ReleaseCustody hands everything a principal is custodian of back to the
// librarian (custody never lapses) and returns what it held.
func ReleaseCustody(ctx context.Context, conn *sql.Conn, principalID string, now time.Time) ([]Custody, error) {
	held, err := CustodyHeldBy(ctx, conn, principalID)
	if err != nil {
		return nil, err
	}
	if _, err := conn.ExecContext(ctx, `UPDATE v_custody SET custodian = NULL, since = ? WHERE custodian = ?`,
		FormatTime(now), principalID); err != nil {
		return nil, obs.E(obs.Internal, "release custody", err)
	}
	return held, nil
}
