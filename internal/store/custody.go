package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

// Custody says who answers for a folder or table. Custodian "" means the
// librarian, or the Chief of Staff while there is none.
type Custody struct {
	Kind      string // folder, table
	Target    string // the row that decided it: the folder itself or the nearest one above
	Custodian string
}

// CustodyOfTable returns the table's custody row; found is false when the
// table has none.
func CustodyOfTable(ctx context.Context, conn *sql.Conn, table string) (c Custody, found bool, err error) {
	return custodyRow(ctx, conn, `SELECT kind, target, custodian FROM v_custody WHERE kind = 'table' AND target = ?`, table)
}

// CustodyOfPath returns the custody of a folder or item: the row of the
// nearest folder that contains it (a folder contains itself). found is
// false when no folder above it has a row.
func CustodyOfPath(ctx context.Context, conn *sql.Conn, path string) (c Custody, found bool, err error) {
	folders := Ancestors(path)
	if len(folders) == 0 {
		return Custody{}, false, nil
	}
	q := `SELECT kind, target, custodian FROM v_custody WHERE kind = 'folder' AND target IN (?` +
		strings.Repeat(`, ?`, len(folders)-1) + `) ORDER BY length(target) DESC LIMIT 1`
	args := make([]any, len(folders))
	for i, f := range folders {
		args[i] = f
	}
	return custodyRow(ctx, conn, q, args...)
}

func custodyRow(ctx context.Context, conn *sql.Conn, q string, args ...any) (Custody, bool, error) {
	var c Custody
	var who sql.NullString
	err := conn.QueryRowContext(ctx, q, args...).Scan(&c.Kind, &c.Target, &who)
	if errors.Is(err, sql.ErrNoRows) {
		return Custody{}, false, nil
	}
	if err != nil {
		return Custody{}, false, obs.E(obs.Internal, "read custody", err)
	}
	c.Custodian = who.String
	return c, true, nil
}

// SetCustodian assigns a folder or table to a principal; "" hands it back
// to the librarian.
func SetCustodian(ctx context.Context, conn *sql.Conn, kind, target, custodian string, now time.Time) error {
	_, err := conn.ExecContext(ctx,
		`INSERT INTO v_custody (kind, target, custodian, since) VALUES (?, ?, ?, ?)
		 ON CONFLICT (kind, target) DO UPDATE SET custodian = excluded.custodian, since = excluded.since`,
		kind, target, nullString(custodian), FormatTime(now))
	if err != nil {
		return obs.E(obs.Internal, "set custodian", err)
	}
	return nil
}

// Ancestors returns the folders that contain path, nearest first. A folder
// path (ending in "/") is its own nearest; an item's nearest is the folder
// it sits in. "a/b/c" gives ["a/b/", "a/"].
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

// CustodyHeldBy returns the folders and tables a principal is the named
// custodian of, folders first, each by name.
func CustodyHeldBy(ctx context.Context, conn *sql.Conn, principalID string) ([]Custody, error) {
	rows, err := conn.QueryContext(ctx,
		`SELECT kind, target, custodian FROM v_custody WHERE custodian = ? ORDER BY kind, target`, principalID)
	if err != nil {
		return nil, obs.E(obs.Internal, "list custody of a principal", err)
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
		return nil, obs.E(obs.Internal, "list custody of a principal", err)
	}
	return out, nil
}

// TableExists reports whether a bot-made table of that name is in the file.
// Veratheon's own tables and SQLite's are never bot tables.
func TableExists(ctx context.Context, conn *sql.Conn, name string) (bool, error) {
	var n int
	err := conn.QueryRowContext(ctx,
		`SELECT count(*) FROM sqlite_schema WHERE type IN ('table', 'view') AND name = ?
		 AND name NOT LIKE 'v\_%' ESCAPE '\' AND name NOT LIKE 'sqlite\_%' ESCAPE '\'`, name).Scan(&n)
	if err != nil {
		return false, obs.E(obs.Internal, "look for a table", err)
	}
	return n > 0, nil
}
