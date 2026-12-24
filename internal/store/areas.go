package store

import (
	"context"
	"database/sql"
	"strings"
	"time"

	"github.com/rafritts/veratheon/internal/obs"
)

// Area is one row of v_areas.
type Area struct {
	Name        string
	Purpose     string
	Folder      string // ends with "/"
	TablePrefix string // "" when the area holds no tables
	Archived    bool
	CreatedBy   string
	CreatedAt   time.Time
}

const areaCols = `name, purpose, folder, table_prefix, state, created_by, created_at`

func scanArea(row interface{ Scan(...any) error }) (Area, error) {
	var a Area
	var prefix, by sql.NullString
	var state, created string
	if err := row.Scan(&a.Name, &a.Purpose, &a.Folder, &prefix, &state, &by, &created); err != nil {
		return Area{}, err
	}
	a.TablePrefix, a.CreatedBy, a.Archived = prefix.String, by.String, state == "archived"
	var err error
	a.CreatedAt, err = ParseTime(created)
	return a, err
}

// Areas returns every area, by name. A workspace has dozens, not thousands.
func Areas(ctx context.Context, conn *sql.Conn) ([]Area, error) {
	rows, err := conn.QueryContext(ctx, `SELECT `+areaCols+` FROM v_areas ORDER BY name`)
	if err != nil {
		return nil, obs.E(obs.Internal, "list areas", err)
	}
	defer rows.Close()
	var out []Area
	for rows.Next() {
		a, err := scanArea(rows)
		if err != nil {
			return nil, obs.E(obs.Internal, "read area", err)
		}
		out = append(out, a)
	}
	if err := rows.Err(); err != nil {
		return nil, obs.E(obs.Internal, "list areas", err)
	}
	return out, nil
}

// AreaByName returns obs.NotFound when there is no such area.
func AreaByName(ctx context.Context, conn *sql.Conn, name string) (Area, error) {
	a, err := scanArea(conn.QueryRowContext(ctx, `SELECT `+areaCols+` FROM v_areas WHERE name = ?`, name))
	if err != nil {
		return Area{}, notFound(err, "read area")
	}
	return a, nil
}

// InsertArea adds an area.
func InsertArea(ctx context.Context, conn *sql.Conn, a Area) error {
	state := "active"
	if a.Archived {
		state = "archived"
	}
	_, err := conn.ExecContext(ctx, `INSERT INTO v_areas (`+areaCols+`) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		a.Name, a.Purpose, a.Folder, nullString(a.TablePrefix), state, nullString(a.CreatedBy), FormatTime(a.CreatedAt))
	if err != nil {
		return obs.E(obs.Internal, "insert area", err)
	}
	return nil
}

// Ancestors returns every enclosing folder of path, deepest first, each
// ending with "/".
func Ancestors(path string) []string {
	path = strings.TrimPrefix(path, "/")
	if !strings.HasSuffix(path, "/") {
		i := strings.LastIndex(path, "/")
		if i < 0 {
			return nil
		}
		path = path[:i+1]
	}
	var out []string
	for path != "" {
		out = append(out, path)
		i := strings.LastIndex(strings.TrimSuffix(path, "/"), "/")
		path = path[:i+1]
	}
	return out
}
