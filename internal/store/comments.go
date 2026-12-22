package store

import (
	"context"
	"database/sql"
	"strings"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

// The two kinds of comment. There are no others.
const (
	HumanComment = "human_comment"
	BotComment   = "bot_comment"
)

// Thread states.
const (
	ThreadOpen = "open"
	ThreadDone = "done"
)

// Comment events: what a comment did besides saying something.
const (
	CommentSaid   = "comment"
	CommentDone   = "done"
	CommentReopen = "reopen"
)

// Thread is one row of v_comment_threads.
type Thread struct {
	ID           int64
	AnchorKind   string // board, note, doc, folder, area, table, row, principal, group
	Anchor       string
	LineFrom     int // 0 when not on lines
	LineTo       int
	Version      int    // 0 when not pinned to a version
	Quoted       string // the anchored lines at Version
	State        string
	AssigneeKind string // "", principal or group
	Assignee     string
	OpenedBy     string
	OpenedAt     time.Time
	ChangedAt    time.Time
}

// Comment is one row of v_comments.
type Comment struct {
	ID        int64
	Thread    int64
	Kind      string
	Author    string
	Body      string
	Refs      []string // canonical references in Body
	Mentions  string   // " p:<id> g:<name> "
	Event     string
	CreatedAt time.Time
}

const threadCols = `id, anchor_kind, anchor, line_from, line_to, version, quoted, state, assignee_kind, assignee, opened_by, opened_at, changed_at`

func scanThread(row interface{ Scan(...any) error }) (Thread, error) {
	var t Thread
	var from, to, version sql.NullInt64
	var quoted, akind, assignee sql.NullString
	var opened, changed string
	if err := row.Scan(&t.ID, &t.AnchorKind, &t.Anchor, &from, &to, &version, &quoted, &t.State, &akind, &assignee, &t.OpenedBy, &opened, &changed); err != nil {
		return Thread{}, err
	}
	t.LineFrom, t.LineTo, t.Version = int(from.Int64), int(to.Int64), int(version.Int64)
	t.Quoted, t.AssigneeKind, t.Assignee = quoted.String, akind.String, assignee.String
	var err error
	if t.OpenedAt, err = ParseTime(opened); err != nil {
		return Thread{}, err
	}
	t.ChangedAt, err = ParseTime(changed)
	return t, err
}

const commentCols = `id, thread, kind, author, body, refs, mentions, event, created_at`

func scanComment(row interface{ Scan(...any) error }) (Comment, error) {
	var c Comment
	var refs, created string
	if err := row.Scan(&c.ID, &c.Thread, &c.Kind, &c.Author, &c.Body, &refs, &c.Mentions, &c.Event, &created); err != nil {
		return Comment{}, err
	}
	if refs != "" {
		c.Refs = strings.Split(refs, "\n")
	}
	var err error
	c.CreatedAt, err = ParseTime(created)
	return c, err
}

func nullInt(n int) any {
	if n == 0 {
		return nil
	}
	return n
}

// OpenThread adds a thread with its first comment and returns its id, which
// is the first comment's id.
func OpenThread(ctx context.Context, conn *sql.Conn, t Thread, first Comment) (int64, error) {
	first.Thread = 0
	id, err := AddComment(ctx, conn, first)
	if err != nil {
		return 0, err
	}
	if _, err := conn.ExecContext(ctx, `UPDATE v_comments SET thread = ? WHERE id = ?`, id, id); err != nil {
		return 0, obs.E(obs.Internal, "link first comment to its thread", err)
	}
	var quoted any
	if t.LineFrom > 0 {
		quoted = t.Quoted
	}
	_, err = conn.ExecContext(ctx,
		`INSERT INTO v_comment_threads (id, anchor_kind, anchor, line_from, line_to, version, quoted, state, assignee_kind, assignee, opened_by, opened_at, changed_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, 'open', ?, ?, ?, ?, ?)`,
		id, t.AnchorKind, t.Anchor, nullInt(t.LineFrom), nullInt(t.LineTo), nullInt(t.Version), quoted,
		nullString(t.AssigneeKind), nullString(t.Assignee), first.Author, FormatTime(first.CreatedAt), FormatTime(first.CreatedAt))
	if err != nil {
		return 0, obs.E(obs.Internal, "open comment thread", err)
	}
	return id, nil
}

// AddComment adds a comment to c.Thread and returns its id. It does not
// touch the thread's row; TouchThread does.
func AddComment(ctx context.Context, conn *sql.Conn, c Comment) (int64, error) {
	if c.Event == "" {
		c.Event = CommentSaid
	}
	res, err := conn.ExecContext(ctx,
		`INSERT INTO v_comments (thread, kind, author, body, refs, mentions, event, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		c.Thread, c.Kind, c.Author, c.Body, strings.Join(c.Refs, "\n"), c.Mentions, c.Event, FormatTime(c.CreatedAt))
	if err != nil {
		return 0, obs.E(obs.Internal, "add comment", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, obs.E(obs.Internal, "read comment id", err)
	}
	return id, nil
}

// ThreadByID returns obs.NotFound when there is no such thread.
func ThreadByID(ctx context.Context, conn *sql.Conn, id int64) (Thread, error) {
	t, err := scanThread(conn.QueryRowContext(ctx, `SELECT `+threadCols+` FROM v_comment_threads WHERE id = ?`, id))
	if err != nil {
		return Thread{}, notFound(err, "read comment thread")
	}
	return t, nil
}

// ThreadOfComment is the thread a comment id belongs to, so a reply's id
// names its thread too. obs.NotFound when there is no such comment.
func ThreadOfComment(ctx context.Context, conn *sql.Conn, commentID int64) (int64, error) {
	var thread int64
	if err := conn.QueryRowContext(ctx, `SELECT thread FROM v_comments WHERE id = ?`, commentID).Scan(&thread); err != nil {
		return 0, notFound(err, "find comment thread")
	}
	return thread, nil
}

// ThreadComments returns a thread's comments, oldest first.
func ThreadComments(ctx context.Context, conn *sql.Conn, thread int64) ([]Comment, error) {
	rows, err := conn.QueryContext(ctx, `SELECT `+commentCols+` FROM v_comments WHERE thread = ? ORDER BY id`, thread)
	if err != nil {
		return nil, obs.E(obs.Internal, "list thread comments", err)
	}
	defer rows.Close()
	var out []Comment
	for rows.Next() {
		c, err := scanComment(rows)
		if err != nil {
			return nil, obs.E(obs.Internal, "read comment", err)
		}
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		return nil, obs.E(obs.Internal, "list thread comments", err)
	}
	return out, nil
}

// ThreadsByState returns every thread in state ("" for all), oldest first,
// with its comments. A workspace holds hundreds of threads, not millions;
// callers filter by Grants and cap what they show.
func ThreadsByState(ctx context.Context, conn *sql.Conn, state string) ([]Thread, map[int64][]Comment, error) {
	where, args := ``, []any{}
	if state != "" {
		where, args = ` WHERE state = ?`, append(args, state)
	}
	rows, err := conn.QueryContext(ctx, `SELECT `+threadCols+` FROM v_comment_threads`+where+` ORDER BY opened_at, id`, args...)
	if err != nil {
		return nil, nil, obs.E(obs.Internal, "list comment threads", err)
	}
	var threads []Thread
	for rows.Next() {
		t, err := scanThread(rows)
		if err != nil {
			rows.Close()
			return nil, nil, obs.E(obs.Internal, "read comment thread", err)
		}
		threads = append(threads, t)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, nil, obs.E(obs.Internal, "list comment threads", err)
	}
	byThread := map[int64][]Comment{}
	crow, err := conn.QueryContext(ctx, `SELECT `+commentCols+` FROM v_comments ORDER BY id`)
	if err != nil {
		return nil, nil, obs.E(obs.Internal, "list comments", err)
	}
	defer crow.Close()
	for crow.Next() {
		c, err := scanComment(crow)
		if err != nil {
			return nil, nil, obs.E(obs.Internal, "read comment", err)
		}
		byThread[c.Thread] = append(byThread[c.Thread], c)
	}
	if err := crow.Err(); err != nil {
		return nil, nil, obs.E(obs.Internal, "list comments", err)
	}
	return threads, byThread, nil
}

// SetThreadState marks a thread open or done. It returns obs.Conflict when
// the thread is already in that state.
func SetThreadState(ctx context.Context, conn *sql.Conn, id int64, state string, now time.Time) error {
	res, err := conn.ExecContext(ctx,
		`UPDATE v_comment_threads SET state = ?, changed_at = ? WHERE id = ? AND state <> ?`, state, FormatTime(now), id, state)
	if err != nil {
		return obs.E(obs.Internal, "set comment thread state", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return obs.E(obs.Conflict, "comment thread already in that state", nil)
	}
	return nil
}

// AssignThread hands a thread to a principal or a group; kind "" clears it.
func AssignThread(ctx context.Context, conn *sql.Conn, id int64, kind, who string, now time.Time) error {
	_, err := conn.ExecContext(ctx,
		`UPDATE v_comment_threads SET assignee_kind = ?, assignee = ?, changed_at = ? WHERE id = ?`,
		nullString(kind), nullString(who), FormatTime(now), id)
	if err != nil {
		return obs.E(obs.Internal, "assign comment thread", err)
	}
	return nil
}

// TouchThread records that a thread changed, for ordering and "when".
func TouchThread(ctx context.Context, conn *sql.Conn, id int64, now time.Time) error {
	if _, err := conn.ExecContext(ctx, `UPDATE v_comment_threads SET changed_at = ? WHERE id = ?`, FormatTime(now), id); err != nil {
		return obs.E(obs.Internal, "touch comment thread", err)
	}
	return nil
}

// OpenThreadsOn counts the open threads anchored on one thing.
func OpenThreadsOn(ctx context.Context, conn *sql.Conn, kind, anchor string) (int, error) {
	var n int
	err := conn.QueryRowContext(ctx,
		`SELECT count(*) FROM v_comment_threads WHERE state = 'open' AND anchor_kind = ? AND anchor = ?`, kind, anchor).Scan(&n)
	if err != nil {
		return 0, obs.E(obs.Internal, "count open comment threads", err)
	}
	return n, nil
}
