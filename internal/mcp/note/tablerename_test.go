package note

import (
	"context"
	"database/sql"
	"strings"
	"testing"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb/verbtest"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// renameVerb renames a table the way record does: the SQL, then
// store.RenameTable, then the text of notes, in one change.
var renameVerb = verb.Verb{Name: "t", Ops: []verb.Op{{Name: "rename", Mutates: true,
	Build: func(verb.Args) (verb.Work, error) {
		return verb.Work{Run: func(ctx context.Context, tx *workspace.Tx) (answer.Answer, error) {
			if _, err := tx.Conn.ExecContext(ctx, `ALTER TABLE leads RENAME TO deals`); err != nil {
				return answer.Answer{}, err
			}
			if err := store.RenameTable(ctx, tx.Conn, "leads", "deals", ""); err != nil {
				return answer.Answer{}, err
			}
			f, err := RewriteTableReferences(ctx, tx, "leads", "deals")
			return answer.Answer{Body: f}, err
		}}, nil
	}}}}

// A renamed table keeps everything that named it: the text of notes and
// their stored references, handles, lineage and comment threads, for the
// table and its rows.
func TestATableRenameKeepsEverythingAttached(t *testing.T) {
	e := newEnv(t)
	e.Setup(func(ctx context.Context, conn *sql.Conn, now time.Time) error {
		for _, q := range []string{
			`CREATE TABLE leads (id INTEGER PRIMARY KEY)`,
			`INSERT INTO v_handles (name, kind, target, row_id, made_by, made_at) VALUES ('big', 'row', 'leads', '42', 'p_sales-bot', '2026-01-01T00:00:00.000Z')`,
			`INSERT INTO v_links (from_kind, from_key, to_kind, to_key, declared_at) VALUES ('table', 'leads', 'text', 'a call', '2026-01-01T00:00:00.000Z'),
			   ('note', '9', 'row', 'leads/42', '2026-01-01T00:00:00.000Z')`,
		} {
			if _, err := conn.ExecContext(ctx, q); err != nil {
				return err
			}
		}
		_, err := store.OpenThread(ctx, conn, store.Thread{AnchorKind: "row", Anchor: "leads/42", OpenedBy: "p_sales-bot", OpenedAt: now, ChangedAt: now},
			store.Comment{Kind: "bot_comment", Author: "p_sales-bot", Body: "x", CreatedAt: now})
		return err
	})
	e.ok(e.sales, "write", verb.Args{"path": "general/plan", "body": "See #leads, #leads/42 and #big; `#leads` in code stays.\n"})

	got := e.Do(e.A, e.sales, renameVerb, "rename", nil)
	verbtest.Want(t, got, obs.OK)
	if !strings.Contains(got.Body, "1 note rewritten to #deals (general/plan)") {
		t.Fatalf("finding: %s", got.Body)
	}
	if body := e.note("general/plan").Body; body != "See #deals, #deals/42 and #big; `#leads` in code stays.\n" {
		t.Fatalf("body: %q", body)
	}
	left := verbtest.Read(e.World, func(ctx context.Context, conn *sql.Conn) (int, error) {
		var n int
		err := conn.QueryRowContext(ctx, `SELECT
		   (SELECT count(*) FROM v_handles WHERE target = 'leads') +
		   (SELECT count(*) FROM v_links WHERE from_key = 'leads' OR to_key LIKE 'leads%') +
		   (SELECT count(*) FROM v_refs r JOIN v_notes n ON n.id = r.note_id AND n.version = r.version WHERE r.to_key LIKE 'leads%') +
		   (SELECT count(*) FROM v_comment_threads WHERE anchor LIKE 'leads%')`).Scan(&n)
		return n, err
	})
	if left != 0 {
		t.Fatalf("%d things still name leads", left)
	}
	moved := verbtest.Read(e.World, func(ctx context.Context, conn *sql.Conn) (int, error) {
		var n int
		err := conn.QueryRowContext(ctx, `SELECT
		   (SELECT count(*) FROM v_handles WHERE target = 'deals' AND row_id = '42') +
		   (SELECT count(*) FROM v_links WHERE from_key = 'deals' OR to_key = 'deals/42') +
		   (SELECT count(*) FROM v_comment_threads WHERE anchor = 'deals/42')`).Scan(&n)
		return n, err
	})
	if moved != 4 {
		t.Fatalf("%d of 4 moved", moved)
	}
}
