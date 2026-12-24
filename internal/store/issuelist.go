package store

import (
	"context"
	"database/sql"
	"strings"
	"time"

	"github.com/rafritts/veratheon/internal/obs"
)

// IssueFilter picks issues for a list. Zero fields do not filter.
type IssueFilter struct {
	Statuses   []string
	Principal  string
	Unassigned bool
	Label      string
	OpenedBy   string
	Skip       int
	Limit      int // 0: no limit
}

func (f IssueFilter) where() (string, []any) {
	var conds []string
	var args []any
	if len(f.Statuses) > 0 {
		conds = append(conds, `i.status IN (`+marks(len(f.Statuses))+`)`)
		for _, s := range f.Statuses {
			args = append(args, s)
		}
	}
	switch {
	case f.Unassigned:
		conds = append(conds, `i.assignee IS NULL`)
	case f.Principal != "":
		conds = append(conds, `i.assignee = ?`)
		args = append(args, f.Principal)
	}
	if f.Label != "" {
		conds = append(conds, `EXISTS (SELECT 1 FROM v_issue_labels l WHERE l.issue_id = i.id AND l.label = ?)`)
		args = append(args, f.Label)
	}
	if f.OpenedBy != "" {
		conds = append(conds, `i.opened_by = ?`)
		args = append(args, f.OpenedBy)
	}
	if len(conds) == 0 {
		return "", args
	}
	return " WHERE " + strings.Join(conds, " AND "), args
}

func marks(n int) string { return strings.TrimSuffix(strings.Repeat("?,", n), ",") }

// issueOrder lists active issues first, in progress, open, blocked, by
// number; then closed ones, the most recently closed first.
const issueOrder = ` ORDER BY CASE i.status WHEN 'in_progress' THEN 0 WHEN 'open' THEN 1 WHEN 'blocked' THEN 2 ELSE 3 END,
	CASE WHEN i.closed_at IS NULL THEN i.id END, i.closed_at DESC, i.id DESC`

// ListIssues is the issues f picks, one page, with their labels, and how
// many it picks in all.
func ListIssues(ctx context.Context, conn *sql.Conn, f IssueFilter) ([]Issue, int, error) {
	where, args := f.where()
	var total int
	if err := conn.QueryRowContext(ctx, `SELECT count(*) FROM v_issues i`+where, args...).Scan(&total); err != nil {
		return nil, 0, obs.E(obs.Internal, "count issues", err)
	}
	q := `SELECT ` + prefixed("i.", issueCols) + ` FROM v_issues i` + where + issueOrder
	if f.Limit > 0 {
		q += ` LIMIT ? OFFSET ?`
		args = append(args, f.Limit, f.Skip)
	}
	rows, err := conn.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, 0, obs.E(obs.Internal, "list issues", err)
	}
	defer rows.Close()
	var out []Issue
	var ids []int64
	for rows.Next() {
		i, err := scanIssue(rows)
		if err != nil {
			return nil, 0, obs.E(obs.Internal, "read issue", err)
		}
		out = append(out, i)
		ids = append(ids, i.ID)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, obs.E(obs.Internal, "list issues", err)
	}
	labels, err := issueLabels(ctx, conn, ids)
	if err != nil {
		return nil, 0, err
	}
	for k := range out {
		out[k].Labels = labels[out[k].ID]
	}
	return out, total, nil
}

func prefixed(p, cols string) string {
	parts := strings.Split(cols, ", ")
	for i := range parts {
		parts[i] = p + parts[i]
	}
	return strings.Join(parts, ", ")
}

// IssueCounts is how many issues f picks in each status; f.Statuses is
// ignored.
func IssueCounts(ctx context.Context, conn *sql.Conn, f IssueFilter) (map[string]int, error) {
	f.Statuses = nil
	where, args := f.where()
	rows, err := conn.QueryContext(ctx, `SELECT i.status, count(*) FROM v_issues i`+where+` GROUP BY i.status`, args...)
	if err != nil {
		return nil, obs.E(obs.Internal, "count issues by status", err)
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var s string
		var n int
		if err := rows.Scan(&s, &n); err != nil {
			return nil, obs.E(obs.Internal, "count issues by status", err)
		}
		out[s] = n
	}
	return out, rows.Err()
}

// IssueLabelsInUse is every label on any issue, with how many active
// issues carry it.
func IssueLabelsInUse(ctx context.Context, conn *sql.Conn) (map[string]int, error) {
	rows, err := conn.QueryContext(ctx,
		`SELECT l.label, sum(i.status IN ('open', 'in_progress', 'blocked')) FROM v_issue_labels l JOIN v_issues i ON i.id = l.issue_id GROUP BY l.label`)
	if err != nil {
		return nil, obs.E(obs.Internal, "read labels in use", err)
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var l string
		var n int
		if err := rows.Scan(&l, &n); err != nil {
			return nil, obs.E(obs.Internal, "read labels in use", err)
		}
		out[l] = n
	}
	return out, rows.Err()
}

// IssueActivity is what the briefing's plate needs of one issue that
// concerns a principal: the issue, the last entry on its timeline by
// someone else, and when the principal itself last acted on it.
type IssueActivity struct {
	Issue      Issue
	OtherAt    time.Time
	OtherBy    string
	OtherKind  string
	OwnLastAct time.Time
}

// IssuesConcerning is every issue that concerns a principal: assigned to
// it, opened by it, or naming it in its text or on its timeline; each
// with its latest activity.
func IssuesConcerning(ctx context.Context, conn *sql.Conn, principal string) ([]IssueActivity, error) {
	args := []any{principal, principal, "% p:" + principal + " %", "% p:" + principal + " %"}
	cond := `i.assignee = ? OR i.opened_by = ? OR i.mentions LIKE ? OR EXISTS (SELECT 1 FROM v_issue_events e WHERE e.issue_id = i.id AND e.mentions LIKE ?)`
	q := `SELECT ` + prefixed("i.", issueCols) + `,
		(SELECT e.at || '|' || e.principal_id || '|' || e.kind FROM v_issue_events e WHERE e.issue_id = i.id AND e.principal_id <> ? ORDER BY e.id DESC LIMIT 1),
		(SELECT max(e.at) FROM v_issue_events e WHERE e.issue_id = i.id AND e.principal_id = ?)
		FROM v_issues i WHERE ` + cond + ` ORDER BY i.changed_at DESC, i.id DESC LIMIT 200`
	all := append([]any{principal, principal}, args...)
	rows, err := conn.QueryContext(ctx, q, all...)
	if err != nil {
		return nil, obs.E(obs.Internal, "read issues concerning a principal", err)
	}
	defer rows.Close()
	var out []IssueActivity
	for rows.Next() {
		var a IssueActivity
		var other, own sql.NullString
		var assignee, closedBy, closedAt sql.NullString
		var opened, changed string
		i := &a.Issue
		if err := rows.Scan(&i.ID, &i.Title, &i.Body, &i.Version, &i.Status, &i.StatusNote, &assignee, &i.Mentions,
			&i.OpenedBy, &opened, &i.ChangedBy, &changed, &closedBy, &closedAt, &other, &own); err != nil {
			return nil, obs.E(obs.Internal, "read issue activity", err)
		}
		i.Assignee, i.ClosedBy = assignee.String, closedBy.String
		if i.OpenedAt, err = ParseTime(opened); err != nil {
			return nil, err
		}
		if i.ChangedAt, err = ParseTime(changed); err != nil {
			return nil, err
		}
		if closedAt.Valid {
			if i.ClosedAt, err = ParseTime(closedAt.String); err != nil {
				return nil, err
			}
		}
		if parts := strings.SplitN(other.String, "|", 3); other.Valid && len(parts) == 3 {
			if a.OtherAt, err = ParseTime(parts[0]); err != nil {
				return nil, err
			}
			a.OtherBy, a.OtherKind = parts[1], parts[2]
		}
		if own.Valid {
			if a.OwnLastAct, err = ParseTime(own.String); err != nil {
				return nil, err
			}
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// IssueReads is when a principal last read each issue (issue op=read,
// from the trail), by issue target ("issues/14"). The trail keeps calls in
// detail for LogKept, and a read reaches it with the next write.
func IssueReads(ctx context.Context, conn *sql.Conn, principal string) (map[string]time.Time, error) {
	rows, err := conn.QueryContext(ctx,
		`SELECT target, max(at) FROM v_log WHERE principal_id = ? AND verb = 'issue' AND op = 'read' AND outcome = 'ok' GROUP BY target`, principal)
	if err != nil {
		return nil, obs.E(obs.Internal, "read issue reads", err)
	}
	defer rows.Close()
	out := map[string]time.Time{}
	for rows.Next() {
		var target, at string
		if err := rows.Scan(&target, &at); err != nil {
			return nil, obs.E(obs.Internal, "read issue reads", err)
		}
		t, err := ParseTime(at)
		if err != nil {
			return nil, err
		}
		out[target] = t
	}
	return out, rows.Err()
}
