package store

import (
	"context"
	"database/sql"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

// Flagged is what the human may want a look at since a moment: refused
// calls, calls a bot was allowed by its rank where no Grant would have
// allowed them (the human's own calls are above Grants and not counted),
// and Rules broken on purpose with a declared reason.
type Flagged struct {
	Refused      int
	Overrides    int
	Declarations int
}

// FlaggedSince counts what was flagged at or after since.
func FlaggedSince(ctx context.Context, conn *sql.Conn, since time.Time) (Flagged, error) {
	var f Flagged
	at := FormatTime(since)
	err := conn.QueryRowContext(ctx,
		`SELECT coalesce(sum(outcome = 'refused'), 0), coalesce(sum(override = 1 AND caller_kind <> 'human'), 0)
		 FROM v_log WHERE at >= ?`, at).Scan(&f.Refused, &f.Overrides)
	if err != nil {
		return f, obs.E(obs.Internal, "count flagged calls", err)
	}
	if err := conn.QueryRowContext(ctx, `SELECT count(*) FROM v_declarations WHERE at >= ?`, at).Scan(&f.Declarations); err != nil {
		return f, obs.E(obs.Internal, "count declarations", err)
	}
	return f, nil
}

// FileBytes is the size of the workspace file as SQLite lays it out.
func FileBytes(ctx context.Context, conn *sql.Conn) (int64, error) {
	var pages, size int64
	if err := conn.QueryRowContext(ctx, `SELECT page_count, page_size FROM pragma_page_count(), pragma_page_size()`).Scan(&pages, &size); err != nil {
		return 0, obs.E(obs.Internal, "read the file's size", err)
	}
	return pages * size, nil
}
