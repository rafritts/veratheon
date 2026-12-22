package store

import (
	"context"
	"database/sql"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

// HumanBehind is the human a code's maker answers for: the maker itself
// when it is a human, the human who connected it when it is a bot or a
// guest, and "" when that is not known (a bot let in before it was
// recorded, Veratheon's own two, a code with no maker recorded).
func HumanBehind(ctx context.Context, conn *sql.Conn, makerID string) (string, error) {
	if makerID == "" {
		return "", nil
	}
	var kind string
	var by sql.NullString
	err := conn.QueryRowContext(ctx, `SELECT kind, connected_by FROM v_principals WHERE id = ?`, makerID).Scan(&kind, &by)
	if err == sql.ErrNoRows {
		return "", nil
	}
	if err != nil {
		return "", obs.E(obs.Internal, "read who connected a code's maker", err)
	}
	if Kind(kind) == KindHuman {
		return makerID, nil
	}
	return by.String, nil
}

// SetConnectedBy records the human whose code let the principal in; ""
// records that it is not known.
func SetConnectedBy(ctx context.Context, conn *sql.Conn, principalID, humanID string) error {
	if _, err := conn.ExecContext(ctx, `UPDATE v_principals SET connected_by = ? WHERE id = ?`,
		nullString(humanID), principalID); err != nil {
		return obs.E(obs.Internal, "record who connected a principal", err)
	}
	return nil
}

// ConnectedBy is, for every principal with one recorded, the human who
// connected it.
func ConnectedBy(ctx context.Context, conn *sql.Conn) (map[string]string, error) {
	rows, err := conn.QueryContext(ctx, `SELECT id, connected_by FROM v_principals WHERE connected_by IS NOT NULL`)
	if err != nil {
		return nil, obs.E(obs.Internal, "read who connected each principal", err)
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var id, by string
		if err := rows.Scan(&id, &by); err != nil {
			return nil, obs.E(obs.Internal, "read who connected each principal", err)
		}
		out[id] = by
	}
	if err := rows.Err(); err != nil {
		return nil, obs.E(obs.Internal, "read who connected each principal", err)
	}
	return out, nil
}
