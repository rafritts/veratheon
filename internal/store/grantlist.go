package store

import (
	"context"
	"database/sql"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

// AllGrants returns every Grant in the workspace, oldest first. A workspace
// has dozens, not thousands.
func AllGrants(ctx context.Context, conn *sql.Conn) ([]Grant, error) {
	rows, err := conn.QueryContext(ctx, `SELECT `+grantCols+` FROM v_grants ORDER BY id`)
	if err != nil {
		return nil, obs.E(obs.Internal, "list all Grants", err)
	}
	defer rows.Close()
	var out []Grant
	for rows.Next() {
		var g Grant
		var group, principal, by sql.NullString
		var made string
		if err := rows.Scan(&g.ID, &group, &principal, &g.Level, &g.OnKind, &g.Target, &by, &made); err != nil {
			return nil, obs.E(obs.Internal, "read Grant", err)
		}
		g.Group, g.PrincipalID, g.MadeBy = group.String, principal.String, by.String
		if g.MadeAt, err = ParseTime(made); err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	if err := rows.Err(); err != nil {
		return nil, obs.E(obs.Internal, "list all Grants", err)
	}
	return out, nil
}

// HasGrant reports whether exactly this Grant exists.
func HasGrant(ctx context.Context, conn *sql.Conn, g Grant) (bool, error) {
	var n int
	err := conn.QueryRowContext(ctx,
		`SELECT count(*) FROM v_grants WHERE coalesce(group_name, '') = ? AND coalesce(principal_id, '') = ?
		 AND level = ? AND on_kind = ? AND target = ?`,
		g.Group, g.PrincipalID, g.Level, g.OnKind, g.Target).Scan(&n)
	if err != nil {
		return false, obs.E(obs.Internal, "look for a Grant", err)
	}
	return n > 0, nil
}

// DeleteGrant removes exactly this Grant and reports whether there was one.
func DeleteGrant(ctx context.Context, conn *sql.Conn, g Grant) (bool, error) {
	res, err := conn.ExecContext(ctx,
		`DELETE FROM v_grants WHERE coalesce(group_name, '') = ? AND coalesce(principal_id, '') = ?
		 AND level = ? AND on_kind = ? AND target = ?`,
		g.Group, g.PrincipalID, g.Level, g.OnKind, g.Target)
	if err != nil {
		return false, obs.E(obs.Internal, "remove Grant", err)
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// DeleteGrantsTo removes every Grant made to a principal by name and
// returns how many there were.
func DeleteGrantsTo(ctx context.Context, conn *sql.Conn, principalID string) (int, error) {
	res, err := conn.ExecContext(ctx, `DELETE FROM v_grants WHERE principal_id = ?`, principalID)
	if err != nil {
		return 0, obs.E(obs.Internal, "remove Grants made by name", err)
	}
	n, _ := res.RowsAffected()
	return int(n), nil
}
