package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

// Issue statuses. Active ones are open, in progress and blocked; done and
// dropped close an issue.
const (
	IssueOpen       = "open"
	IssueInProgress = "in_progress"
	IssueBlocked    = "blocked"
	IssueDone       = "done"
	IssueDropped    = "dropped"
)

// IssueActive says whether a status is one of an issue still being worked.
func IssueActive(status string) bool {
	return status == IssueOpen || status == IssueInProgress || status == IssueBlocked
}

// Issue timeline events.
const (
	IssueOpened    = "opened"
	IssueComment   = "comment"
	IssueTitle     = "title"
	IssueBody      = "body"
	IssueStatus    = "status"
	IssueAssignee  = "assignee"
	IssueLabelsSet = "labels"
	IssueClosed    = "closed"
	IssueReopened  = "reopened"
)

// Assignee kinds, as in comment threads.
const (
	AssignPrincipal = "principal"
	AssignGroup     = "group"
)

// Issue is one row of v_issues with its labels.
type Issue struct {
	ID           int64
	Title        string
	Body         string
	Version      int
	Status       string
	StatusNote   string
	AssigneeKind string // "", principal or group
	Assignee     string // a principal id or a group name
	Mentions     string // " p:<id> g:<name> " named in the text
	OpenedBy     string
	OpenedAt     time.Time
	ChangedBy    string
	ChangedAt    time.Time
	ClosedBy     string
	ClosedAt     time.Time // zero while active
	Labels       []string
}

// IssueEvent is one entry of an issue's timeline.
type IssueEvent struct {
	ID        int64
	IssueID   int64
	At        time.Time
	Principal string
	Kind      string
	Before    string
	After     string
	Text      string
	Mentions  string
	Version   int
	Why       string
	RequestID string
	Likely    []IssueLikely // the opened event's: active issues the title resembled
}

// IssueLikely is an active issue a new issue's title resembled when it
// was opened.
type IssueLikely struct {
	N      int64    `json:"n"`
	Shared []string `json:"shared"` // the new title's significant words it held
	All    bool     `json:"all"`    // it held every one
}

const issueCols = `id, title, body, version, status, status_note, assignee_kind, assignee, mentions, opened_by, opened_at, changed_by, changed_at, closed_by, closed_at`

func scanIssue(row interface{ Scan(...any) error }) (Issue, error) {
	var i Issue
	var akind, assignee, closedBy, closedAt sql.NullString
	var opened, changed string
	if err := row.Scan(&i.ID, &i.Title, &i.Body, &i.Version, &i.Status, &i.StatusNote, &akind, &assignee, &i.Mentions,
		&i.OpenedBy, &opened, &i.ChangedBy, &changed, &closedBy, &closedAt); err != nil {
		return Issue{}, err
	}
	i.AssigneeKind, i.Assignee, i.ClosedBy = akind.String, assignee.String, closedBy.String
	var err error
	if i.OpenedAt, err = ParseTime(opened); err != nil {
		return Issue{}, err
	}
	if i.ChangedAt, err = ParseTime(changed); err != nil {
		return Issue{}, err
	}
	if closedAt.Valid {
		if i.ClosedAt, err = ParseTime(closedAt.String); err != nil {
			return Issue{}, err
		}
	}
	return i, nil
}

// InsertIssue adds an issue with its labels and its opened event, and
// returns its number.
func InsertIssue(ctx context.Context, conn *sql.Conn, i Issue, ev IssueEvent) (int64, error) {
	at := FormatTime(i.OpenedAt)
	res, err := conn.ExecContext(ctx,
		`INSERT INTO v_issues (title, body, version, status, status_note, assignee_kind, assignee, mentions, opened_by, opened_at, changed_by, changed_at)
		 VALUES (?, ?, 1, 'open', '', ?, ?, ?, ?, ?, ?, ?)`,
		i.Title, i.Body, nullString(i.AssigneeKind), nullString(i.Assignee), i.Mentions, i.OpenedBy, at, i.OpenedBy, at)
	if err != nil {
		return 0, obs.E(obs.Internal, "insert issue", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, obs.E(obs.Internal, "read issue id", err)
	}
	if err := SetIssueLabels(ctx, conn, id, i.Labels); err != nil {
		return 0, err
	}
	ev.IssueID, ev.Kind, ev.Version = id, IssueOpened, 1
	if _, err := AddIssueEvent(ctx, conn, ev); err != nil {
		return 0, err
	}
	return id, nil
}

// SaveIssue writes an issue's changeable fields as i holds them.
func SaveIssue(ctx context.Context, conn *sql.Conn, i Issue) error {
	var closedAt any
	if !i.ClosedAt.IsZero() {
		closedAt = FormatTime(i.ClosedAt)
	}
	_, err := conn.ExecContext(ctx,
		`UPDATE v_issues SET title = ?, body = ?, version = ?, status = ?, status_note = ?, assignee_kind = ?, assignee = ?, mentions = ?,
		 changed_by = ?, changed_at = ?, closed_by = ?, closed_at = ? WHERE id = ?`,
		i.Title, i.Body, i.Version, i.Status, i.StatusNote, nullString(i.AssigneeKind), nullString(i.Assignee), i.Mentions,
		i.ChangedBy, FormatTime(i.ChangedAt), nullString(i.ClosedBy), closedAt, i.ID)
	if err != nil {
		return obs.E(obs.Internal, "save issue", err)
	}
	return nil
}

// SetIssueLabels replaces an issue's labels.
func SetIssueLabels(ctx context.Context, conn *sql.Conn, id int64, labels []string) error {
	if _, err := conn.ExecContext(ctx, `DELETE FROM v_issue_labels WHERE issue_id = ?`, id); err != nil {
		return obs.E(obs.Internal, "clear issue labels", err)
	}
	for _, l := range labels {
		if _, err := conn.ExecContext(ctx, `INSERT OR IGNORE INTO v_issue_labels (issue_id, label) VALUES (?, ?)`, id, l); err != nil {
			return obs.E(obs.Internal, "label issue", err)
		}
	}
	return nil
}

// AddIssueEvent adds an entry to an issue's timeline.
func AddIssueEvent(ctx context.Context, conn *sql.Conn, e IssueEvent) (int64, error) {
	likely := ""
	if len(e.Likely) > 0 {
		b, err := json.Marshal(e.Likely)
		if err != nil {
			return 0, obs.E(obs.Internal, "encode likely duplicates", err)
		}
		likely = string(b)
	}
	res, err := conn.ExecContext(ctx,
		`INSERT INTO v_issue_events (issue_id, at, principal_id, kind, before, after, text, mentions, version, why, request_id, likely)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		e.IssueID, FormatTime(e.At), e.Principal, e.Kind, e.Before, e.After, e.Text, e.Mentions, e.Version, e.Why, nullString(e.RequestID), likely)
	if err != nil {
		return 0, obs.E(obs.Internal, "add issue event", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, obs.E(obs.Internal, "read issue event id", err)
	}
	return id, nil
}

// IssueOpenedLikely is what an issue's title resembled when it was opened.
func IssueOpenedLikely(ctx context.Context, conn *sql.Conn, id int64) ([]IssueLikely, error) {
	var raw string
	err := conn.QueryRowContext(ctx, `SELECT likely FROM v_issue_events WHERE issue_id = ? AND kind = 'opened'`, id).Scan(&raw)
	if err == sql.ErrNoRows || (err == nil && raw == "") {
		return nil, nil
	}
	if err != nil {
		return nil, obs.E(obs.Internal, "read likely duplicates", err)
	}
	var out []IssueLikely
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return nil, obs.E(obs.Internal, "decode likely duplicates", err)
	}
	return out, nil
}

// IssueByID returns obs.NotFound when there is no such issue.
func IssueByID(ctx context.Context, conn *sql.Conn, id int64) (Issue, error) {
	i, err := scanIssue(conn.QueryRowContext(ctx, `SELECT `+issueCols+` FROM v_issues WHERE id = ?`, id))
	if err == sql.ErrNoRows {
		return Issue{}, obs.E(obs.NotFound, "no such issue", nil)
	}
	if err != nil {
		return Issue{}, obs.E(obs.Internal, "read issue", err)
	}
	labels, err := issueLabels(ctx, conn, []int64{id})
	if err != nil {
		return Issue{}, err
	}
	i.Labels = labels[id]
	return i, nil
}

// LastIssueID is the highest issue number given out, 0 before the first.
func LastIssueID(ctx context.Context, conn *sql.Conn) (int64, error) {
	var n int64
	err := conn.QueryRowContext(ctx, `SELECT coalesce((SELECT seq FROM sqlite_sequence WHERE name = 'v_issues'), 0)`).Scan(&n)
	if err != nil {
		return 0, obs.E(obs.Internal, "read last issue number", err)
	}
	return n, nil
}

func issueLabels(ctx context.Context, conn *sql.Conn, ids []int64) (map[int64][]string, error) {
	out := map[int64][]string{}
	if len(ids) == 0 {
		return out, nil
	}
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	rows, err := conn.QueryContext(ctx, `SELECT issue_id, label FROM v_issue_labels WHERE issue_id IN (`+
		strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")+`) ORDER BY issue_id, label`, args...)
	if err != nil {
		return nil, obs.E(obs.Internal, "read issue labels", err)
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var l string
		if err := rows.Scan(&id, &l); err != nil {
			return nil, obs.E(obs.Internal, "read issue labels", err)
		}
		out[id] = append(out[id], l)
	}
	return out, rows.Err()
}

// IssueEvents is up to limit entries of an issue's timeline, oldest first,
// skipping the first skip; and how many there are in all.
func IssueEvents(ctx context.Context, conn *sql.Conn, id int64, skip, limit int) ([]IssueEvent, int, error) {
	var total int
	if err := conn.QueryRowContext(ctx, `SELECT count(*) FROM v_issue_events WHERE issue_id = ?`, id).Scan(&total); err != nil {
		return nil, 0, obs.E(obs.Internal, "count issue events", err)
	}
	rows, err := conn.QueryContext(ctx,
		`SELECT id, issue_id, at, principal_id, kind, before, after, text, mentions, version, why, coalesce(request_id, '')
		 FROM v_issue_events WHERE issue_id = ? ORDER BY id LIMIT ? OFFSET ?`, id, limit, skip)
	if err != nil {
		return nil, 0, obs.E(obs.Internal, "read issue events", err)
	}
	defer rows.Close()
	var out []IssueEvent
	for rows.Next() {
		var e IssueEvent
		var at string
		if err := rows.Scan(&e.ID, &e.IssueID, &at, &e.Principal, &e.Kind, &e.Before, &e.After, &e.Text, &e.Mentions, &e.Version, &e.Why, &e.RequestID); err != nil {
			return nil, 0, obs.E(obs.Internal, "read issue event", err)
		}
		if e.At, err = ParseTime(at); err != nil {
			return nil, 0, err
		}
		out = append(out, e)
	}
	return out, total, rows.Err()
}

// IssueText is an issue's title and body at one version of its text, and
// who made that version and when.
type IssueText struct {
	Version     int
	Title, Body string
	By          string
	At          time.Time
}

// IssueTextAt is an issue's text as it was at a version, read back from its
// timeline: the opened event holds the first title and body, and each title
// and body event the text it made, in after.
func IssueTextAt(ctx context.Context, conn *sql.Conn, id int64, version int) (IssueText, bool, error) {
	rows, err := conn.QueryContext(ctx,
		`SELECT kind, before, after, principal_id, at FROM v_issue_events WHERE issue_id = ? AND kind IN ('opened', 'title', 'body') AND version <= ? ORDER BY id`, id, version)
	if err != nil {
		return IssueText{}, false, obs.E(obs.Internal, "read issue text history", err)
	}
	defer rows.Close()
	t := IssueText{Version: version}
	ok := false
	for rows.Next() {
		var kind, before, after, at string
		if err := rows.Scan(&kind, &before, &after, &t.By, &at); err != nil {
			return IssueText{}, false, obs.E(obs.Internal, "read issue text history", err)
		}
		if t.At, err = ParseTime(at); err != nil {
			return IssueText{}, false, err
		}
		ok = true
		switch kind {
		case IssueOpened:
			t.Title, t.Body = before, after
		case IssueTitle:
			t.Title = after
		case IssueBody:
			t.Body = after
		}
	}
	return t, ok, rows.Err()
}
