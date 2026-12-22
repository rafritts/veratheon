package issue

import (
	"context"
	"database/sql"
	"strings"
	"testing"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb/verbtest"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

func TestLabel(t *testing.T) {
	cases := []struct{ in, want string }{
		{"finance", "finance"},
		{"sales_metro_businesses", "sales-metro-businesses"},
		{" Needs Data ", "needs-data"},
		{"Q3", "q3"},
		{"", ""},
		{"Not a label!", ""},
		{"_leading", ""},
		{strings.Repeat("a", 200), ""},
	}
	for _, c := range cases {
		got, err := Label(c.in)
		if (err != nil) != (c.want == "") || got != c.want {
			t.Errorf("Label(%q) = %q, %v; want %q", c.in, got, err, c.want)
		}
	}
}

// labels=data,sales_metro_businesses was once refused. It is stored
// as sales-metro-businesses, the receipt says so, and a list filtered by
// the form sent finds it.
func TestLabelsAreNormalised(t *testing.T) {
	s := newScene(t)
	opened := s.do(s.sales, "open", verb.Args{"title": "Metro sales are missing", "labels": "data,sales_metro_businesses"})
	verbtest.Want(t, opened, obs.OK)
	has(t, opened.Render(), "labels data, sales-metro-businesses", "labels: stored sales_metro_businesses as sales-metro-businesses")

	plain := s.do(s.sales, "open", verb.Args{"title": "Rotate the shared keys", "labels": "data"})
	verbtest.Want(t, plain, obs.OK)
	hasNot(t, plain.Render(), "labels: stored")

	found := s.do(s.fin, "list", verb.Args{"label": "sales_metro_businesses"})
	verbtest.Want(t, found, obs.OK)
	has(t, found.Render(), "labelled sales-metro-businesses (1 of 1)", "Metro sales are missing")

	changed := s.do(s.sales, "change", verb.Args{"id": "1", "labels": []any{"Sales Metro"}})
	verbtest.Want(t, changed, obs.OK)
	has(t, changed.Render(), "labels sales-metro", "labels: stored Sales Metro as sales-metro")

	verbtest.Want(t, s.do(s.sales, "change", verb.Args{"id": "1", "labels": "data,sales metro!"}), obs.BadRequest)
}

// "Filed by @vetter-2." once put the issue on its own author's
// plate. Naming yourself in your own issue or comment puts nothing on
// your plate and the receipt does not say it does; naming others does.
func TestNamingYourself(t *testing.T) {
	s := newScene(t)
	opened := s.do(s.sales, "open", verb.Args{"title": "Q3 figure is stale", "body": "Filed by @sales-bot. @fin-bot please check."})
	verbtest.Want(t, opened, obs.OK)
	has(t, opened.Render(), "names @fin-bot: it is on their plate")
	hasNot(t, opened.Render(), "names @sales-bot", "@sales-bot:")

	s.Clock.Advance(time.Minute)
	own := s.do(s.ops, "comment", verb.Args{"id": "1", "body": "@ops-bot will look tomorrow."})
	verbtest.Want(t, own, obs.OK)
	hasNot(t, own.Render(), "names", "their plate")

	s.Clock.Advance(time.Minute)
	verbtest.Want(t, s.do(s.sales, "comment", verb.Args{"id": "1", "body": "Thanks."}), obs.OK)

	plate := func(id, name string) string {
		return verbtest.Read(s.World, func(ctx context.Context, conn *sql.Conn) (string, error) {
			p, _, err := Plate(ctx, conn, workspace.Caller{ID: id, Name: name, Kind: store.KindBot, Rank: store.RankWorking, Groups: []string{"everyone"}}, s.Clock.Now())
			return p, err
		})
	}
	hasNot(t, plate("p_ops-bot", "ops-bot"), "#issues/1")
	has(t, plate("p_fin-bot", "fin-bot"), "#issues/1", "names you")
	stored := verbtest.Read(s.World, func(ctx context.Context, conn *sql.Conn) (string, error) {
		i, err := store.IssueByID(ctx, conn, 1)
		return i.Mentions, err
	})
	if strings.Contains(stored, "p_sales-bot") || !strings.Contains(stored, "p_fin-bot") {
		t.Errorf("stored mentions = %q, want fin-bot and not sales-bot", stored)
	}
}

// A list once showed dropped issues only as a count, with no way to see
// them. Beside the
// count, next: names the call that lists them, keeping the other filters.
func TestDroppedAreOneCallAway(t *testing.T) {
	s := newScene(t)
	verbtest.Want(t, s.do(s.sales, "open", verb.Args{"title": "Rotate the shared keys", "labels": "ops"}), obs.OK)
	verbtest.Want(t, s.do(s.sales, "open", verb.Args{"title": "Archive the old ledger", "labels": "ops"}), obs.OK)
	verbtest.Want(t, s.do(s.sales, "close", verb.Args{"id": "2", "as": "dropped", "note": "not needed"}), obs.OK)

	l := s.do(s.fin, "list", verb.Args{"label": "ops"}).Render()
	has(t, l, "open 1 · dropped 1", "next:   issue op=read id=1 · issue op=list status=dropped label=ops")
	dropped := s.do(s.fin, "list", verb.Args{"label": "ops", "status": "dropped"}).Render()
	has(t, dropped, "Archive the old ledger")
	hasNot(t, dropped, "status=dropped")
	hasNot(t, s.do(s.fin, "list", verb.Args{"status": "all"}).Render(), "status=dropped")
}
