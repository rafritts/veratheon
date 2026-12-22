package store

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

// Desk states.
const (
	DeskOpen     = "open"
	DeskGranted  = "granted"
	DeskDeclined = "declined"
	DeskDone     = "done"
)

// What a request left for the human asks for (v_desk.human_only): the
// setting only the human changes that way. Only the human resolves such a
// request, and the service resolves it when the human makes the change.
const (
	HumanOnlyVisibility = "visibility" // make the workspace public
	HumanOnlyDeletion   = "deletion"   // ask for the workspace's deletion
)

// DeskRequest is one row of v_desk.
type DeskRequest struct {
	ID         int64
	FiledBy    string
	Ask        string
	Why        string
	WantLevel  string // "" when the request carries no Grant
	WantOn     string // "finance/", "table leads", "area finance"
	HumanOnly  string // "" or HumanOnlyVisibility, HumanOnlyDeletion
	State      string
	Note       string
	ResolvedBy string
	FiledAt    time.Time
	ResolvedAt time.Time // zero while open
}

const deskCols = `id, filed_by, ask, why, want_level, want_on, human_only, state, note, resolved_by, filed_at, resolved_at`

func scanDesk(row interface{ Scan(...any) error }) (DeskRequest, error) {
	var d DeskRequest
	var level, on, human, by, resolved sql.NullString
	var filed string
	if err := row.Scan(&d.ID, &d.FiledBy, &d.Ask, &d.Why, &level, &on, &human, &d.State, &d.Note, &by, &filed, &resolved); err != nil {
		return DeskRequest{}, err
	}
	d.WantLevel, d.WantOn, d.HumanOnly, d.ResolvedBy = level.String, on.String, human.String, by.String
	var err error
	if d.FiledAt, err = ParseTime(filed); err != nil {
		return DeskRequest{}, err
	}
	d.ResolvedAt, err = parseNullTime(resolved)
	return d, err
}

// FileDesk adds an open request and returns its id.
func FileDesk(ctx context.Context, conn *sql.Conn, d DeskRequest) (int64, error) {
	res, err := conn.ExecContext(ctx,
		`INSERT INTO v_desk (filed_by, ask, why, want_level, want_on, human_only, filed_at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		d.FiledBy, d.Ask, d.Why, nullString(d.WantLevel), nullString(d.WantOn), nullString(d.HumanOnly), FormatTime(d.FiledAt))
	if err != nil {
		return 0, obs.E(obs.Internal, "file desk request", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, obs.E(obs.Internal, "read desk request id", err)
	}
	return id, nil
}

// DeskByID returns obs.NotFound when there is no such request.
func DeskByID(ctx context.Context, conn *sql.Conn, id int64) (DeskRequest, error) {
	d, err := scanDesk(conn.QueryRowContext(ctx, `SELECT `+deskCols+` FROM v_desk WHERE id = ?`, id))
	if err != nil {
		return DeskRequest{}, notFound(err, "read desk request")
	}
	return d, nil
}

// ResolveDesk closes an open request. It returns obs.Conflict when the
// request was already resolved.
func ResolveDesk(ctx context.Context, conn *sql.Conn, id int64, state, note, by string, now time.Time) error {
	res, err := conn.ExecContext(ctx,
		`UPDATE v_desk SET state = ?, note = ?, resolved_by = ?, resolved_at = ? WHERE id = ? AND state = 'open'`,
		state, note, nullString(by), FormatTime(now), id)
	if err != nil {
		return obs.E(obs.Internal, "resolve desk request", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return obs.E(obs.Conflict, "desk request is not open", nil)
	}
	return nil
}

// OpenHumanOnly returns the open request left for the human that asks for
// what (HumanOnlyVisibility or HumanOnlyDeletion), if there is one: at
// most one is open at a time.
func OpenHumanOnly(ctx context.Context, conn *sql.Conn, what string) (DeskRequest, bool, error) {
	d, err := scanDesk(conn.QueryRowContext(ctx,
		`SELECT `+deskCols+` FROM v_desk WHERE human_only = ? AND state = 'open'`, what))
	if errors.Is(err, sql.ErrNoRows) {
		return DeskRequest{}, false, nil
	}
	if err != nil {
		return DeskRequest{}, false, obs.E(obs.Internal, "read open request for the human", err)
	}
	return d, true, nil
}

// DeskFilter narrows a desk listing.
type DeskFilter struct {
	FiledBy  string // "" for every filer
	OpenOnly bool
	Limit    int
}

// DeskList returns requests oldest first, up to f.Limit, and how many match
// in all.
func DeskList(ctx context.Context, conn *sql.Conn, f DeskFilter) ([]DeskRequest, int, error) {
	where, args := `WHERE 1 = 1`, []any{}
	if f.FiledBy != "" {
		where += ` AND filed_by = ?`
		args = append(args, f.FiledBy)
	}
	if f.OpenOnly {
		where += ` AND state = 'open'`
	}
	var total int
	if err := conn.QueryRowContext(ctx, `SELECT count(*) FROM v_desk `+where, args...).Scan(&total); err != nil {
		return nil, 0, obs.E(obs.Internal, "count desk requests", err)
	}
	order := ` ORDER BY filed_at, id`
	if !f.OpenOnly {
		// A bot's own list: open ones first, then the most recently resolved.
		order = ` ORDER BY state <> 'open', coalesce(resolved_at, filed_at) DESC, id DESC`
		if f.FiledBy == "" {
			order = ` ORDER BY filed_at, id`
		}
	}
	rows, err := conn.QueryContext(ctx, `SELECT `+deskCols+` FROM v_desk `+where+order+` LIMIT ?`, append(args, f.Limit)...)
	if err != nil {
		return nil, 0, obs.E(obs.Internal, "list desk requests", err)
	}
	defer rows.Close()
	var out []DeskRequest
	for rows.Next() {
		d, err := scanDesk(rows)
		if err != nil {
			return nil, 0, obs.E(obs.Internal, "read desk request", err)
		}
		out = append(out, d)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, obs.E(obs.Internal, "list desk requests", err)
	}
	return out, total, nil
}
