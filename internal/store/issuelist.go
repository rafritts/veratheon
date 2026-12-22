package store

import (
	"context"
	"database/sql"
	"strings"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

// IssueFilter picks issues for a list. Zero fields do not filter.
type IssueFilter struct {
	Statuses []string
	// Whose: issues assigned to this principal or to any of these groups;
	// Unassigned: issues assigned to no one. Both empty: anyone's.
	Principal  string
	Groups     []string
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
	case f.Principal != "" || len(f.Groups) > 0:
		var who []string
		if f.Principal != "" {
			who = append(who, `(i.assignee_kind = 'principal' AND i.assignee = ?)`)
			args = append(args, f.Principal)
		}
		if len(f.Groups) > 0 {
			who = append(who, `(i.assignee_kind = 'group' AND i.assignee IN (`+marks(len(f.Groups))+`))`)
			for _, g := range f.Groups {
				args = append(args, g)
			}
		}
		conds = append(conds, `(`+strings.Join(who, " OR ")+`)`)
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

// UnassignIssues takes every active issue assigned to kind/who off its
// assignee, recording why on each timeline, and returns their numbers. An
// evicted bot and a removed group hold nothing.
func UnassignIssues(ctx context.Context, conn *sql.Conn, kind, who, by, why string, now time.Time) ([]int64, error) {
	f := IssueFilter{Statuses: []string{IssueOpen, IssueInProgress, IssueBlocked}}
	if kind == AssignGroup {
		f.Groups = []string{who}
	} else {
		f.Principal = who
	}
	list, _, err := ListIssues(ctx, conn, f)
	if err != nil {
		return nil, err
	}
	var out []int64
	for _, i := range list {
		before := i.AssigneeKind + ":" + i.Assignee
		i.AssigneeKind, i.Assignee, i.ChangedBy, i.ChangedAt = "", "", by, now
		if err := SaveIssue(ctx, conn, i); err != nil {
			return nil, err
		}
		if _, err := AddIssueEvent(ctx, conn, IssueEvent{IssueID: i.ID, At: now, Principal: by, Kind: IssueAssignee,
			Before: before, Version: i.Version, Why: why}); err != nil {
			return nil, err
		}
		out = append(out, i.ID)
	}
	return out, nil
}

// IssueActivity is what the briefing's plate needs of one issue that
// concerns a bot: the issue, the last entry on its timeline by someone
// else, and when the bot itself last acted on it.
type IssueActivity struct {
	Issue      Issue
	OtherAt    time.Time // zero when only the bot has acted on it
	OtherBy    string
	OtherKind  string
	OwnLastAct time.Time
}

// IssuesConcerning is every issue that concerns a principal: assigned to
// it or to one of its groups, opened by it, or naming it or one of its
// groups in its text or on its timeline; each with its latest activity.
// Closed issues are included, so an opener learns its issue was closed.
func IssuesConcerning(ctx context.Context, conn *sql.Conn, principal string, groups []string) ([]IssueActivity, error) {
	likes := []string{`i.mentions LIKE ?`}
	args := []any{principal, principal, "% p:" + principal + " %"}
	evLikes := []string{`e.mentions LIKE ?`}
	evArgs := []any{"% p:" + principal + " %"}
	for _, g := range groups {
		likes = append(likes, `i.mentions LIKE ?`)
		args = append(args, "% g:"+g+" %")
		evLikes = append(evLikes, `e.mentions LIKE ?`)
		evArgs = append(evArgs, "% g:"+g+" %")
	}
	cond := `(i.assignee_kind = 'principal' AND i.assignee = ?) OR i.opened_by = ? OR ` + strings.Join(likes, " OR ")
	if len(groups) > 0 {
		cond += ` OR (i.assignee_kind = 'group' AND i.assignee IN (` + marks(len(groups)) + `))`
		for _, g := range groups {
			args = append(args, g)
		}
	}
	cond += ` OR EXISTS (SELECT 1 FROM v_issue_events e WHERE e.issue_id = i.id AND (` + strings.Join(evLikes, " OR ") + `))`
	args = append(args, evArgs...)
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
		var akind, assignee, closedBy, closedAt sql.NullString
		var opened, changed string
		i := &a.Issue
		if err := rows.Scan(&i.ID, &i.Title, &i.Body, &i.Version, &i.Status, &i.StatusNote, &akind, &assignee, &i.Mentions,
			&i.OpenedBy, &opened, &i.ChangedBy, &changed, &closedBy, &closedAt, &other, &own); err != nil {
			return nil, obs.E(obs.Internal, "read issue activity", err)
		}
		i.AssigneeKind, i.Assignee, i.ClosedBy = akind.String, assignee.String, closedBy.String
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
