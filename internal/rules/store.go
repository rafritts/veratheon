package rules

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
)

const ruleCols = `id, on_kind, target, kind, params, statement, coalesce(made_by, ''), made_at, coalesce(removed_by, ''), removed_at`

func scanRule(row interface{ Scan(...any) error }) (Rule, error) {
	var r Rule
	var onKind, kind, params, madeAt string
	var removedAt sql.NullString
	if err := row.Scan(&r.ID, &onKind, &r.On.Name, &kind, &params, &r.Statement, &r.MadeBy, &madeAt, &r.RemovedBy, &removedAt); err != nil {
		return Rule{}, err
	}
	r.On.Kind, r.Kind = OnKind(onKind), Kind(kind)
	if err := json.Unmarshal([]byte(params), &r.Params); err != nil {
		return Rule{}, obs.E(obs.Internal, "decode rule params", err)
	}
	var err error
	if r.MadeAt, err = store.ParseTime(madeAt); err != nil {
		return Rule{}, err
	}
	if removedAt.Valid {
		r.RemovedAt, err = store.ParseTime(removedAt.String)
	}
	return r, err
}

// Insert stores a new Rule and returns it with its id.
func Insert(ctx context.Context, conn *sql.Conn, r Rule) (Rule, error) {
	params, err := json.Marshal(r.Params)
	if err != nil {
		return Rule{}, obs.E(obs.Internal, "encode rule params", err)
	}
	res, err := conn.ExecContext(ctx,
		`INSERT INTO v_rules (on_kind, target, kind, params, statement, made_by, made_at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		string(r.On.Kind), r.On.Name, string(r.Kind), string(params), r.Statement, nullable(r.MadeBy), store.FormatTime(r.MadeAt))
	if err != nil {
		return Rule{}, obs.E(obs.Internal, "insert rule", err)
	}
	if r.ID, err = res.LastInsertId(); err != nil {
		return Rule{}, obs.E(obs.Internal, "read new rule id", err)
	}
	return r, store.RecordStructureChange(ctx, conn, store.StructureChange{At: r.MadeAt, PrincipalID: r.MadeBy,
		Kind: store.StructRule, Target: structureName(r), After: "in force: " + r.Statement})
}

// structureName is how a structure change names a Rule: "Rule 3 on
// folder ops/ (title)".
func structureName(r Rule) string {
	return fmt.Sprintf("Rule %d on %s (%s)", r.ID, r.On, r.Kind)
}

// InForce returns every Rule in force, by id. A workspace has dozens.
func InForce(ctx context.Context, conn *sql.Conn) ([]Rule, error) {
	rows, err := conn.QueryContext(ctx, `SELECT `+ruleCols+` FROM v_rules WHERE removed_at IS NULL ORDER BY id`)
	if err != nil {
		return nil, obs.E(obs.Internal, "list rules", err)
	}
	defer rows.Close()
	var out []Rule
	for rows.Next() {
		r, err := scanRule(rows)
		if err != nil {
			return nil, obs.E(obs.Internal, "read rule", err)
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, obs.E(obs.Internal, "list rules", err)
	}
	return out, nil
}

// ByID returns a Rule, in force or removed, or obs.NotFound.
func ByID(ctx context.Context, conn *sql.Conn, id int64) (Rule, error) {
	r, err := scanRule(conn.QueryRowContext(ctx, `SELECT `+ruleCols+` FROM v_rules WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Rule{}, obs.E(obs.NotFound, "read rule", nil)
	}
	if err != nil {
		return Rule{}, obs.E(obs.Internal, "read rule", err)
	}
	return r, nil
}

// Remove takes a Rule out of force. A Rule already removed is
// obs.NotFound.
func Remove(ctx context.Context, conn *sql.Conn, id int64, by string, now time.Time) error {
	r, err := ByID(ctx, conn, id)
	if err != nil {
		return err
	}
	res, err := conn.ExecContext(ctx,
		`UPDATE v_rules SET removed_by = ?, removed_at = ? WHERE id = ? AND removed_at IS NULL`,
		nullable(by), store.FormatTime(now), id)
	if err != nil {
		return obs.E(obs.Internal, "remove rule", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return obs.E(obs.NotFound, "no rule in force with the id", nil)
	}
	return store.RecordStructureChange(ctx, conn, store.StructureChange{At: now, PrincipalID: by,
		Kind: store.StructRule, Target: structureName(r), Before: "in force: " + r.Statement})
}

func nullable(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// Areas returns the active areas as the checker needs them.
func Areas(ctx context.Context, conn *sql.Conn) ([]Area, error) {
	all, err := store.Areas(ctx, conn)
	if err != nil {
		return nil, err
	}
	var out []Area
	for _, a := range all {
		if !a.Archived {
			out = append(out, Area{Name: a.Name, Folder: a.Folder})
		}
	}
	return out, nil
}
