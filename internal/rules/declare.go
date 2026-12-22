package rules

import (
	"context"
	"database/sql"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/limits"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
)

// MaxReason is the longest reason a declaration may carry.
const MaxReason = limits.DeclareBytes

// Declaration is a Rule broken on purpose: who, when, which Rule, the
// reason, and the item and version the write made.
type Declaration struct {
	ID          int64
	RuleID      int64
	PrincipalID string
	At          time.Time
	Reason      string
	ItemKind    string // note
	ItemID      int64
	Item        string // the path when it was written
	Version     int
	Verb, Op    string
	Wrong       string
}

// Declare records one declaration and returns its id. It is written in
// the same transaction as the write it excuses, so a write that runs again
// on a fresh copy of the file records it once.
func Declare(ctx context.Context, conn *sql.Conn, d Declaration) (int64, error) {
	res, err := conn.ExecContext(ctx,
		`INSERT INTO v_declarations (rule_id, principal_id, at, reason, item_kind, item_id, item, version, verb, op, wrong)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		d.RuleID, d.PrincipalID, store.FormatTime(d.At), d.Reason, d.ItemKind, d.ItemID, d.Item, d.Version, d.Verb, d.Op, d.Wrong)
	if err != nil {
		return 0, obs.E(obs.Internal, "insert declaration", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, obs.E(obs.Internal, "read new declaration id", err)
	}
	return id, nil
}

// Declarations returns the newest declarations first, at most limit.
func Declarations(ctx context.Context, conn *sql.Conn, limit int) ([]Declaration, error) {
	rows, err := conn.QueryContext(ctx,
		`SELECT id, rule_id, principal_id, at, reason, item_kind, coalesce(item_id, 0), item, coalesce(version, 0), verb, op, wrong
		 FROM v_declarations ORDER BY at DESC, id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, obs.E(obs.Internal, "list declarations", err)
	}
	defer rows.Close()
	var out []Declaration
	for rows.Next() {
		var d Declaration
		var at string
		if err := rows.Scan(&d.ID, &d.RuleID, &d.PrincipalID, &at, &d.Reason, &d.ItemKind, &d.ItemID, &d.Item, &d.Version, &d.Verb, &d.Op, &d.Wrong); err != nil {
			return nil, obs.E(obs.Internal, "read declaration", err)
		}
		if d.At, err = store.ParseTime(at); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	if err := rows.Err(); err != nil {
		return nil, obs.E(obs.Internal, "list declarations", err)
	}
	return out, nil
}
