package store

import (
	"context"
	"database/sql"
	"errors"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

// Keys in v_meta that this package owns. Other packages keep their own keys
// under a prefix of their own, such as "retention.".
const (
	MetaSchemaVersion = "schema_version"
	MetaWorkspaceID   = "workspace_id"
)

// MetaGet reads one key. ok is false when the key is not set.
func MetaGet(ctx context.Context, conn *sql.Conn, key string) (value string, ok bool, err error) {
	err = conn.QueryRowContext(ctx, `SELECT value FROM v_meta WHERE key = ?`, key).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, obs.E(obs.Internal, "read v_meta", err)
	}
	return value, true, nil
}

// MetaSet sets one key.
func MetaSet(ctx context.Context, conn *sql.Conn, key, value string) error {
	_, err := conn.ExecContext(ctx,
		`INSERT INTO v_meta (key, value) VALUES (?, ?)
		 ON CONFLICT (key) DO UPDATE SET value = excluded.value`, key, value)
	if err != nil {
		return obs.E(obs.Internal, "write v_meta", err)
	}
	return nil
}

// EnsureWorkspaceID records which workspace the file belongs to, the first
// time a write sees it. Prepare cannot: it is not told the id.
func EnsureWorkspaceID(ctx context.Context, conn *sql.Conn, workspaceID string) error {
	_, err := conn.ExecContext(ctx,
		`INSERT INTO v_meta (key, value) VALUES (?, ?) ON CONFLICT (key) DO NOTHING`,
		MetaWorkspaceID, workspaceID)
	if err != nil {
		return obs.E(obs.Internal, "record workspace id", err)
	}
	return nil
}
