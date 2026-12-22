package store

import (
	"context"
	"database/sql"
	"strings"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

// Grant is one row of v_grants. Exactly one of Group and PrincipalID is set.
type Grant struct {
	ID          int64
	Group       string
	PrincipalID string
	Level       string // read, write, manage
	OnKind      string // folder, table, area
	Target      string // a folder ending in "/", a table name, or an area name
	MadeBy      string
	MadeAt      time.Time
}

const grantCols = `id, group_name, principal_id, level, on_kind, target, made_by, made_at`

// GrantsFor returns every Grant made to the principal by name or to any of
// the given groups.
func GrantsFor(ctx context.Context, conn *sql.Conn, principalID string, groups []string) ([]Grant, error) {
	q := `SELECT ` + grantCols + ` FROM v_grants WHERE principal_id = ?`
	args := []any{principalID}
	if len(groups) > 0 {
		q += ` OR group_name IN (?` + strings.Repeat(`, ?`, len(groups)-1) + `)`
		for _, g := range groups {
			args = append(args, g)
		}
	}
	return grantRows(ctx, conn, q+` ORDER BY id`, args...)
}

func grantRows(ctx context.Context, conn *sql.Conn, q string, args ...any) ([]Grant, error) {
	rows, err := conn.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, obs.E(obs.Internal, "list Grants", err)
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
		return nil, obs.E(obs.Internal, "list Grants", err)
	}
	return out, nil
}

// InsertGrant makes a Grant. Making one that already exists is not an error.
func InsertGrant(ctx context.Context, conn *sql.Conn, g Grant) error {
	_, err := conn.ExecContext(ctx,
		`INSERT INTO v_grants (group_name, principal_id, level, on_kind, target, made_by, made_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?) ON CONFLICT DO NOTHING`,
		nullString(g.Group), nullString(g.PrincipalID), g.Level, g.OnKind, g.Target,
		nullString(g.MadeBy), FormatTime(g.MadeAt))
	if err != nil {
		return obs.E(obs.Internal, "insert Grant", err)
	}
	return nil
}

// GroupsHolding is the groups holding a Grant (any level, read included)
// on an area or on its folder, by name.
func GroupsHolding(ctx context.Context, conn *sql.Conn, area, folder string) ([]string, error) {
	rows, err := conn.QueryContext(ctx,
		`SELECT DISTINCT group_name FROM v_grants WHERE group_name IS NOT NULL
		 AND ((on_kind = 'area' AND target = ?) OR (on_kind = 'folder' AND target = ?)) ORDER BY group_name`, area, folder)
	if err != nil {
		return nil, obs.E(obs.Internal, "list groups holding a Grant", err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var g string
		if err := rows.Scan(&g); err != nil {
			return nil, obs.E(obs.Internal, "read group holding a Grant", err)
		}
		out = append(out, g)
	}
	return out, rows.Err()
}
