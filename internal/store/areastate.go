package store

import (
	"context"
	"database/sql"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

// SetAreaArchived archives an area or brings it back. An archived area
// keeps its name, folder and prefix; its Grants stop covering anything.
func SetAreaArchived(ctx context.Context, conn *sql.Conn, name string, archived bool) error {
	state := "active"
	if archived {
		state = "archived"
	}
	res, err := conn.ExecContext(ctx, `UPDATE v_areas SET state = ? WHERE name = ?`, state, name)
	if err != nil {
		return obs.E(obs.Internal, "set area state", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return obs.E(obs.NotFound, "no area by that name", nil)
	}
	return nil
}
