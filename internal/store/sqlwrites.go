package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

// SQLWrite is one row of v_sql_writes: the statement text of a call that
// changed something, the tables it touched and how many rows changed. The
// text can hold literals, so it is kept in the file and nowhere else.
type SQLWrite struct {
	PrincipalID string
	RequestID   string
	At          time.Time
	Statement   string
	Reads       []string
	Writes      []string
	Shapes      []string // "drop_table fin_leads"
	RowsChanged int
	Duration    time.Duration
	Kind        string // sql, file, load, undo, recover; "" is sql
	Undoes      int64  // for an undo, the change it took back
	Why         string // the caller's why, as sent
}

// Kinds of change in v_sql_writes.
const (
	ChangeSQL     = "sql"
	ChangeFile    = "file"
	ChangeLoad    = "load"
	ChangeUndo    = "undo"
	ChangeRecover = "recover"
)

// InsertSQLWrite records a call's statement text and returns the change's
// id, which its changed rows and changes of shape point at.
func InsertSQLWrite(ctx context.Context, conn *sql.Conn, w SQLWrite) (int64, error) {
	list := func(v []string) string {
		if v == nil {
			v = []string{}
		}
		b, _ := json.Marshal(v)
		return string(b)
	}
	kind := w.Kind
	if kind == "" {
		kind = ChangeSQL
	}
	var undoes any
	if w.Undoes > 0 {
		undoes = w.Undoes
	}
	res, err := conn.ExecContext(ctx,
		`INSERT INTO v_sql_writes (principal_id, request_id, at, statement, reads, writes, shapes, rows_changed, duration_ms, kind, undoes, why)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		nullString(w.PrincipalID), nullString(w.RequestID), FormatTime(w.At), w.Statement,
		list(w.Reads), list(w.Writes), list(w.Shapes), w.RowsChanged, w.Duration.Milliseconds(), kind, undoes, w.Why)
	if err != nil {
		return 0, obs.E(obs.Internal, "insert sql write", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, obs.E(obs.Internal, "read new change id", err)
	}
	return id, nil
}

// CallTime is when the principal's call with this request id changed
// something through SQL; found is false when it did not.
func CallTime(ctx context.Context, conn *sql.Conn, principalID, requestID string) (time.Time, bool, error) {
	var at string
	err := conn.QueryRowContext(ctx,
		`SELECT at FROM v_sql_writes WHERE principal_id = ? AND request_id = ? ORDER BY at LIMIT 1`,
		principalID, requestID).Scan(&at)
	if errors.Is(err, sql.ErrNoRows) {
		return time.Time{}, false, nil
	}
	if err != nil {
		return time.Time{}, false, obs.E(obs.Internal, "find call time", err)
	}
	t, err := ParseTime(at)
	return t, err == nil, err
}

// SpendConfirmation records that a confirmation code was used. used is
// true when it had been used already, in which case nothing is recorded.
// Codes older than keep are forgotten first: they have lapsed and can no
// longer be presented.
func SpendConfirmation(ctx context.Context, conn *sql.Conn, codeHash, principalID string, now time.Time, keep time.Duration) (used bool, err error) {
	if _, err := conn.ExecContext(ctx, `DELETE FROM v_confirmations WHERE used_at < ?`, FormatTime(now.Add(-keep))); err != nil {
		return false, obs.E(obs.Internal, "forget lapsed confirmations", err)
	}
	res, err := conn.ExecContext(ctx,
		`INSERT INTO v_confirmations (code_hash, principal_id, used_at) VALUES (?, ?, ?) ON CONFLICT DO NOTHING`,
		codeHash, principalID, FormatTime(now))
	if err != nil {
		return false, obs.E(obs.Internal, "spend confirmation", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, obs.E(obs.Internal, "spend confirmation", err)
	}
	return n == 0, nil
}

// ConfirmationUsed reports whether a code was already used, without
// spending it.
func ConfirmationUsed(ctx context.Context, conn *sql.Conn, codeHash string) (bool, error) {
	var n int
	if err := conn.QueryRowContext(ctx, `SELECT count(*) FROM v_confirmations WHERE code_hash = ?`, codeHash).Scan(&n); err != nil {
		return false, obs.E(obs.Internal, "look up confirmation", err)
	}
	return n > 0, nil
}
