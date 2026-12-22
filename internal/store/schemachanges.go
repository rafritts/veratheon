package store

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

// SchemaChange is one row of v_schema_changes: a change to the shape of a
// bot table or view, with the shape before and after.
type SchemaChange struct {
	Table       string
	Kind        string // create_table, alter_table, rename_table, drop_table, create_index, drop_index, create_view, drop_view
	RenamedTo   string
	Before      string // "" when the table was created
	After       string // "" when it was dropped
	MarkedCopy  bool
	PrincipalID string
	RequestID   string
	At          time.Time
	ChangeID    int64 // the v_sql_writes row of the call
	Why         string
}

// InsertSchemaChange records one change of shape.
func InsertSchemaChange(ctx context.Context, conn *sql.Conn, c SchemaChange) error {
	marked := 0
	if c.MarkedCopy {
		marked = 1
	}
	_, err := conn.ExecContext(ctx,
		`INSERT INTO v_schema_changes (tbl, kind, renamed_to, shape_before, shape_after, marked_copy, principal_id, request_id, at, change_id, why)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		c.Table, c.Kind, c.RenamedTo, nullString(c.Before), nullString(c.After), marked,
		nullString(c.PrincipalID), nullString(c.RequestID), FormatTime(c.At), nullID(c.ChangeID), c.Why)
	if err != nil {
		return obs.E(obs.Internal, "insert schema change", err)
	}
	return nil
}

// LastSchemaChange is the latest change of shape to the table, under its
// current name or as the target of a rename; found is false when none was
// recorded.
func LastSchemaChange(ctx context.Context, conn *sql.Conn, table string) (SchemaChange, bool, error) {
	var c SchemaChange
	var before, after, by, rid sql.NullString
	var marked int
	var at string
	err := conn.QueryRowContext(ctx,
		`SELECT tbl, kind, renamed_to, shape_before, shape_after, marked_copy, principal_id, request_id, at
		 FROM v_schema_changes WHERE tbl = ? OR renamed_to = ? ORDER BY at DESC, id DESC LIMIT 1`, table, table).
		Scan(&c.Table, &c.Kind, &c.RenamedTo, &before, &after, &marked, &by, &rid, &at)
	if errors.Is(err, sql.ErrNoRows) {
		return SchemaChange{}, false, nil
	}
	if err != nil {
		return SchemaChange{}, false, obs.E(obs.Internal, "read last schema change", err)
	}
	c.Before, c.After, c.PrincipalID, c.RequestID = before.String, after.String, by.String, rid.String
	c.MarkedCopy = marked == 1
	c.At, err = ParseTime(at)
	return c, err == nil, err
}
