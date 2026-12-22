package look

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb/verbtest"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
)

// A table of 40 rows shows its first 5, each value cut short, with the
// call that reads more; a bot that may not read it sees none.
func TestLookAtATableShowsItsFirstRows(t *testing.T) {
	s := newScene(t)
	withDocAndTable(s)
	s.Setup(func(ctx context.Context, conn *sql.Conn, now time.Time) error {
		if _, err := conn.ExecContext(ctx, `CREATE TABLE fin_notes (id INTEGER PRIMARY KEY, body TEXT)`); err != nil {
			return err
		}
		for i := 1; i <= 40; i++ {
			if _, err := conn.ExecContext(ctx, `INSERT INTO fin_notes VALUES (?, ?)`, i, fmt.Sprintf("row %d ", i)+strings.Repeat("long words here ", 20)); err != nil {
				return err
			}
		}
		if err := store.RegisterTable(ctx, conn, store.TableRecord{Name: "fin_notes", Area: "finance", CreatedBy: "p_finance-bot", CreatedAt: now}); err != nil {
			return err
		}
		return store.InsertGrant(ctx, conn, store.Grant{Group: "readers", Level: "read", OnKind: "table", Target: "fin_notes", MadeAt: now})
	})
	text := s.look(s.sales, "show", verb.Args{"at": "#fin_notes"}).Render()
	has(t, text, `rows: first 5 of 40; record op=sql sql="SELECT * FROM fin_notes LIMIT 20" for more`,
		"\n    id 1 · body row 1 long words", "\n    id 5 · body row 5 ")
	hasNot(t, text, "id 6 ·")
	for _, l := range strings.Split(text, "\n") {
		if strings.HasPrefix(l, "    id ") && len([]rune(l)) > 4+12+peekCell {
			t.Errorf("a row line is not cut short: %q", l)
		}
	}
	// next: is kept.
	has(t, text, `next:   record op=describe table=fin_notes · record op=sql sql="SELECT * FROM fin_notes LIMIT 20"`)
	verbtest.Want(t, s.look(s.guest, "show", verb.Args{"at": "#fin_notes"}), obs.NoReadGrant)
}

// closer sent look at=#table limit=30 and was told only that look takes
// at and from; it is pointed at record op=sql.
func TestARowArgumentOnLookPointsAtRecordSQL(t *testing.T) {
	why, fix, ok := unknownShow(verb.Args{"at": "#sales_metro_businesses", "limit": 30}, []string{"limit"})
	if !ok || !strings.Contains(why, `look does not take "limit": look at a table shows its first 5 rows; record op=sql reads any rows of it`) ||
		fix.String() != `record op=sql sql="SELECT * FROM sales_metro_businesses LIMIT 20"` {
		t.Errorf("why %q, fix %s, ok %v", why, fix.String(), ok)
	}
	for _, c := range []verb.Args{{"at": "finance/plan", "limit": 3}, {"at": "#fin", "colour": 1}, {"limit": 3}} {
		var unknown []string
		for k := range c {
			if k != "at" {
				unknown = append(unknown, k)
			}
		}
		if _, _, ok := unknownShow(c, unknown); ok {
			t.Errorf("%v is pointed at record op=sql", c)
		}
	}
}
