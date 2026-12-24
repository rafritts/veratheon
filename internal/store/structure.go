package store

import (
	"context"
	"database/sql"
	"time"

	"github.com/rafritts/veratheon/internal/obs"
)

// Kinds of change to the structure, as v_structure_changes keeps them.
const (
	StructRule       = "rule"
	StructArea       = "area"
	StructConvention = "convention"
	StructWorkspace  = "workspace"
	StructQueue      = "queue"
)

// StructureChange is one row of v_structure_changes: what changed in how
// the workspace is organised, and its value before and after. Before is ""
// for something new, After "" for something removed.
type StructureChange struct {
	ID          int64
	At          time.Time
	PrincipalID string
	Kind        string
	Target      string
	Before      string
	After       string
	RequestID   string
	Why         string // the reason the caller gave, "" if none
}

// RecordStructureChange keeps one change to the structure. It is the one
// way rows reach v_structure_changes, called in the transaction that makes
// the change; a change that leaves the value as it was is not kept.
func RecordStructureChange(ctx context.Context, conn *sql.Conn, c StructureChange) error {
	if c.Before == c.After {
		return nil
	}
	_, err := conn.ExecContext(ctx,
		`INSERT INTO v_structure_changes (at, principal_id, kind, target, before, after, request_id, why) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		FormatTime(c.At), nullString(c.PrincipalID), c.Kind, c.Target, c.Before, c.After, nullString(c.RequestID), c.Why)
	if err != nil {
		return obs.E(obs.Internal, "record a structure change", err)
	}
	return nil
}

// StructureChangesSince returns the changes at or after since and before
// until (zero: no end), newest first, up to limit, and how many there are
// in all.
func StructureChangesSince(ctx context.Context, conn *sql.Conn, since, until time.Time, limit int) ([]StructureChange, int, error) {
	end := "9999"
	if !until.IsZero() {
		end = FormatTime(until)
	}
	var total int
	if err := conn.QueryRowContext(ctx, `SELECT count(*) FROM v_structure_changes WHERE at >= ? AND at < ?`, FormatTime(since), end).Scan(&total); err != nil {
		return nil, 0, obs.E(obs.Internal, "count structure changes", err)
	}
	rows, err := conn.QueryContext(ctx,
		`SELECT id, at, coalesce(principal_id, ''), kind, target, before, after, coalesce(request_id, ''), why
		 FROM v_structure_changes WHERE at >= ? AND at < ? ORDER BY at DESC, id DESC LIMIT ?`, FormatTime(since), end, limit)
	if err != nil {
		return nil, 0, obs.E(obs.Internal, "list structure changes", err)
	}
	defer rows.Close()
	var out []StructureChange
	for rows.Next() {
		var c StructureChange
		var at string
		if err := rows.Scan(&c.ID, &at, &c.PrincipalID, &c.Kind, &c.Target, &c.Before, &c.After, &c.RequestID, &c.Why); err != nil {
			return nil, 0, obs.E(obs.Internal, "read structure change", err)
		}
		if c.At, err = ParseTime(at); err != nil {
			return nil, 0, err
		}
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, obs.E(obs.Internal, "list structure changes", err)
	}
	return out, total, nil
}
