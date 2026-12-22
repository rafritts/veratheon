package store

import (
	"context"
	"database/sql"
	"strconv"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

// WorkRef is one reference an issue's text or discussion, or a queue
// item's payload or result, has made. Rows
// are only added: a reference once written stays, keyed by what it named,
// so a note moved later is still found and shown at its current path.
type WorkRef struct {
	FromKind string // issue, or item for a queue item
	FromID   int64
	Written  string // the slash form: #sales_leads/14
	Text     string // as written: "#14 in sales_leads"
	ToKind   string
	ToKey    string
	At       time.Time
}

// AddWorkRefs records references; one already recorded is kept as it was.
func AddWorkRefs(ctx context.Context, conn *sql.Conn, rs []WorkRef) error {
	for _, r := range rs {
		if _, err := conn.ExecContext(ctx,
			`INSERT OR IGNORE INTO v_work_refs (from_kind, from_id, written, text, to_kind, to_key, at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
			r.FromKind, r.FromID, r.Written, r.Text, r.ToKind, r.ToKey, FormatTime(r.At)); err != nil {
			return obs.E(obs.Internal, "insert work reference", err)
		}
	}
	return nil
}

// WorkRefsFrom is what one issue has referenced, oldest first.
func WorkRefsFrom(ctx context.Context, conn *sql.Conn, kind string, id int64) ([]WorkRef, error) {
	return workRefs(ctx, conn, `WHERE from_kind = ? AND from_id = ? ORDER BY at, written`, kind, id)
}

// WorkRefsTo is every issue that has referenced kind/key, oldest first.
func WorkRefsTo(ctx context.Context, conn *sql.Conn, kind, key string) ([]WorkRef, error) {
	return workRefs(ctx, conn, `WHERE to_kind = ? AND to_key = ? ORDER BY at, from_id`, kind, key)
}

func workRefs(ctx context.Context, conn *sql.Conn, where string, args ...any) ([]WorkRef, error) {
	rows, err := conn.QueryContext(ctx, `SELECT from_kind, from_id, written, text, to_kind, to_key, at FROM v_work_refs `+where, args...)
	if err != nil {
		return nil, obs.E(obs.Internal, "read work references", err)
	}
	defer rows.Close()
	var out []WorkRef
	for rows.Next() {
		var r WorkRef
		var at string
		if err := rows.Scan(&r.FromKind, &r.FromID, &r.Written, &r.Text, &r.ToKind, &r.ToKey, &at); err != nil {
			return nil, obs.E(obs.Internal, "read work reference", err)
		}
		if r.At, err = ParseTime(at); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// IssueReferrers is the live notes whose current version refers to an
// issue.
func IssueReferrers(ctx context.Context, conn *sql.Conn, id int64) ([]Referrer, error) {
	return ReferrersOfKey(ctx, conn, "issue", strconv.FormatInt(id, 10))
}
