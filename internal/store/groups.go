package store

import (
	"context"
	"database/sql"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

// GroupsOf returns the groups a principal is in, by name. A team bot is
// always in everyone, which is implied and never stored.
func GroupsOf(ctx context.Context, conn *sql.Conn, p Principal) ([]string, error) {
	var out []string
	if p.Kind == KindBot {
		out = append(out, GroupEveryone)
	}
	rows, err := conn.QueryContext(ctx,
		`SELECT group_name FROM v_group_members WHERE principal_id = ? ORDER BY group_name`, p.ID)
	if err != nil {
		return nil, obs.E(obs.Internal, "list groups of a principal", err)
	}
	defer rows.Close()
	for rows.Next() {
		var g string
		if err := rows.Scan(&g); err != nil {
			return nil, obs.E(obs.Internal, "read group membership", err)
		}
		out = append(out, g)
	}
	if err := rows.Err(); err != nil {
		return nil, obs.E(obs.Internal, "list groups of a principal", err)
	}
	return out, nil
}

// InsertGroup adds a group.
func InsertGroup(ctx context.Context, conn *sql.Conn, name, purpose string, now time.Time) error {
	_, err := conn.ExecContext(ctx,
		`INSERT INTO v_groups (name, purpose, created_at) VALUES (?, ?, ?)`, name, purpose, FormatTime(now))
	if err != nil {
		return obs.E(obs.Internal, "insert group", err)
	}
	return nil
}

// AddMember puts a principal in a group. Already being in it is not an error.
func AddMember(ctx context.Context, conn *sql.Conn, group, principalID string, now time.Time) error {
	_, err := conn.ExecContext(ctx,
		`INSERT INTO v_group_members (group_name, principal_id, added_at) VALUES (?, ?, ?)
		 ON CONFLICT DO NOTHING`, group, principalID, FormatTime(now))
	if err != nil {
		return obs.E(obs.Internal, "add group member", err)
	}
	return nil
}

// Group is one row of v_groups.
type Group struct {
	Name    string
	Purpose string
	Builtin bool
}

// Groups returns every group, by name.
func Groups(ctx context.Context, conn *sql.Conn) ([]Group, error) {
	rows, err := conn.QueryContext(ctx, `SELECT name, purpose, builtin FROM v_groups ORDER BY name`)
	if err != nil {
		return nil, obs.E(obs.Internal, "list groups", err)
	}
	defer rows.Close()
	var out []Group
	for rows.Next() {
		var g Group
		if err := rows.Scan(&g.Name, &g.Purpose, &g.Builtin); err != nil {
			return nil, obs.E(obs.Internal, "read group", err)
		}
		out = append(out, g)
	}
	if err := rows.Err(); err != nil {
		return nil, obs.E(obs.Internal, "list groups", err)
	}
	return out, nil
}

// GroupMembers returns the ids of a group's stored members. Members of
// everyone are implied and never stored, so it has none here.
func GroupMembers(ctx context.Context, conn *sql.Conn, group string) ([]string, error) {
	rows, err := conn.QueryContext(ctx,
		`SELECT principal_id FROM v_group_members WHERE group_name = ? ORDER BY principal_id`, group)
	if err != nil {
		return nil, obs.E(obs.Internal, "list group members", err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, obs.E(obs.Internal, "read group member", err)
		}
		out = append(out, id)
	}
	if err := rows.Err(); err != nil {
		return nil, obs.E(obs.Internal, "list group members", err)
	}
	return out, nil
}
