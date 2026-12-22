package store

import (
	"context"
	"database/sql"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

// searchTextQuery is, per kind, the text of an item that find shows lines
// of: the same text the index holds in its body column.
var searchTextQuery = map[string]string{
	"note":    `SELECT body FROM v_notes WHERE id = CAST(? AS INTEGER)`,
	"doc":     `SELECT coalesce(text, '') FROM v_docs WHERE id = CAST(? AS INTEGER)`,
	"table":   `SELECT description FROM v_tables WHERE name = ?`,
	"pointer": `SELECT description FROM v_pointers WHERE id = CAST(? AS INTEGER)`,
	"bot":     `SELECT purpose FROM v_principals WHERE id = ?`,
	"group":   `SELECT purpose FROM v_groups WHERE name = ?`,
	"comment": `SELECT body FROM v_comments WHERE id = CAST(? AS INTEGER)`,
	"desk":    `SELECT ask || char(10) || why || char(10) || note FROM v_desk WHERE id = CAST(? AS INTEGER)`,
	// As the index holds it (v_issues_search_update): the text, then every
	// comment of the discussion.
	"issue": `SELECT i.body || coalesce(char(10) || (SELECT group_concat(text, char(10)) FROM (
	           SELECT text FROM v_issue_events WHERE issue_id = i.id AND kind = 'comment' ORDER BY id)), '')
	          FROM v_issues i WHERE i.id = CAST(? AS INTEGER)`,
	"item": `SELECT payload || char(10) || progress || char(10) || result FROM v_queue_items WHERE id = CAST(? AS INTEGER)`,
}

// SearchText is the body text of an indexed item, "" when it is gone.
func SearchText(ctx context.Context, conn *sql.Conn, e SearchEntry) (string, error) {
	q, ok := searchTextQuery[e.Kind]
	if !ok {
		return "", obs.E(obs.Internal, "unknown search entry kind", nil)
	}
	var s string
	err := conn.QueryRowContext(ctx, q, e.Key).Scan(&s)
	if err == sql.ErrNoRows {
		return "", nil
	}
	if err != nil {
		return "", obs.E(obs.Internal, "read search text", err)
	}
	return s, nil
}

// CountItems is how many items match expr in the word index: a word's
// document frequency, which find weighs it by. expr must come from package
// search.
func CountItems(ctx context.Context, conn *sql.Conn, expr string) (int, error) {
	var n int
	if err := conn.QueryRowContext(ctx, `SELECT count(*) FROM v_search WHERE v_search MATCH ?`, expr).Scan(&n); err != nil {
		return 0, obs.E(obs.Internal, "count item matches", err)
	}
	return n, nil
}
