package store

import (
	"context"
	"database/sql"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

// RemoveMember takes a principal out of a group and reports whether it was
// in it.
func RemoveMember(ctx context.Context, conn *sql.Conn, group, principalID string) (bool, error) {
	res, err := conn.ExecContext(ctx,
		`DELETE FROM v_group_members WHERE group_name = ? AND principal_id = ?`, group, principalID)
	if err != nil {
		return false, obs.E(obs.Internal, "remove group member", err)
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// LeaveAllGroups takes a principal out of every stored group and returns
// how many it left.
func LeaveAllGroups(ctx context.Context, conn *sql.Conn, principalID string) (int, error) {
	res, err := conn.ExecContext(ctx, `DELETE FROM v_group_members WHERE principal_id = ?`, principalID)
	if err != nil {
		return 0, obs.E(obs.Internal, "leave every group", err)
	}
	n, _ := res.RowsAffected()
	return int(n), nil
}

// DeleteGroup removes a group that is not built in. Its members and the
// Grants made to it go with it (the foreign keys cascade).
func DeleteGroup(ctx context.Context, conn *sql.Conn, name string) error {
	res, err := conn.ExecContext(ctx, `DELETE FROM v_groups WHERE name = ? AND builtin = 0`, name)
	if err != nil {
		return obs.E(obs.Internal, "remove group", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return obs.E(obs.NotFound, "no removable group by that name", nil)
	}
	return nil
}

// GroupByName returns obs.NotFound when there is no such group.
func GroupByName(ctx context.Context, conn *sql.Conn, name string) (Group, error) {
	var g Group
	err := conn.QueryRowContext(ctx, `SELECT name, purpose, builtin FROM v_groups WHERE name = ?`, name).
		Scan(&g.Name, &g.Purpose, &g.Builtin)
	if err != nil {
		return Group{}, notFound(err, "read group")
	}
	return g, nil
}
