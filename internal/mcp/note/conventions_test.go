package note

import (
	"context"
	"database/sql"
	"strings"
	"testing"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb/verbtest"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// Conventions are notes under library/: every principal reads them; only
// the Chief of Staff, the librarian and the human write them.
func TestLibraryIsWrittenByTheRanksAndReadByAll(t *testing.T) {
	e := newRulesEnv(t)
	cos := e.Redeem("chief", store.KindBot, store.RankChiefOfStaff)
	human := workspace.Credential{HumanID: "sb-human"}
	writers := map[string]workspace.Credential{"chief of staff": cos, "librarian": e.librarian, "human": human}
	for who, cred := range writers {
		t.Run(who+" writes", func(t *testing.T) {
			e.ok(cred, "write", verb.Args{"path": "library/" + store.NewID("c"), "body": "Be strict with Grants."})
		})
	}
	e.ok(e.librarian, "write", verb.Args{"path": "library/grants", "body": "Be strict with Grants."})
	for who, cred := range map[string]workspace.Credential{"working bot": e.sales, "guest": e.guest} {
		t.Run(who, func(t *testing.T) {
			verbtest.Want(t, e.do(cred, "write", verb.Args{"path": "library/mine", "body": "x"}), obs.NoWriteGrant)
			verbtest.Want(t, e.do(cred, "edit", verb.Args{"path": "library/grants", "edits": edits("strict", "loose")}), obs.NoWriteGrant)
			verbtest.Want(t, e.do(cred, "remove", verb.Args{"path": "library/grants", "based_on": 1}), obs.NoManageGrant)
			has(t, e.ok(cred, "read", verb.Args{"path": "library/grants"}).Render(), "Be strict with Grants.")
		})
	}
	if e.note("library/grants").Version != 1 {
		t.Fatal("no working bot or guest changed a Convention")
	}
}

// A Convention's writer is told it is one, and how a briefing shows it:
// a Chief of Staff wrote one and could not tell whether bots would see it.
func TestAConventionsReceiptSaysHowBriefingsShowIt(t *testing.T) {
	e := newRulesEnv(t)
	short := e.ok(e.librarian, "write", verb.Args{"path": "library/grants", "body": "Be strict with Grants."}).Render()
	has(t, short, "Convention: this note is one, shown whole in every bot's briefing")
	long := e.ok(e.librarian, "write", verb.Args{"path": "library/long", "body": strings.Repeat("Check the source twice. ", 30)}).Render()
	has(t, long, "Convention: this note is one; at 719 B, over 600 B, briefings show its title and note op=read path=library/long")
	other := e.ok(e.librarian, "write", verb.Args{"path": "general/x", "body": "Not one."}).Render()
	if strings.Contains(other, "Convention:") {
		t.Errorf("a note outside library/ is called a Convention:\n%s", other)
	}
}

// A Chief of Staff could not tell from its receipt whether a
// Grant or its rank let it write library/. Rank does, by design and not as
// an override: the trail says via rank with no override, and the receipt
// says the same in its checked: line, with no by rank: line.
func TestAConventionsReceiptSaysRankAllowedIt(t *testing.T) {
	e := newRulesEnv(t)
	cos := e.Redeem("chief", store.KindBot, store.RankChiefOfStaff)
	text := e.ok(cos, "write", verb.Args{"path": "library/grants", "body": "Be strict with Grants."}).Render()
	has(t, text, "allowed: your rank allowed it: Conventions are your rank's to write and no Grant can be made on library/, so this is no override")
	if strings.Contains(text, "by rank:") {
		t.Errorf("a Convention's write is called an override:\n%s", text)
	}
	rows := verbtest.Read(e.World, func(ctx context.Context, conn *sql.Conn) ([]store.LogEntry, error) {
		return store.LogRows(ctx, conn, 100)
	})
	for _, r := range rows {
		if r.Op == "write" && r.Outcome == "ok" && r.Rank == string(store.RankChiefOfStaff) && (r.Override || r.Via != "rank") {
			t.Errorf("the trail has the write as override=%v via %q, not via rank with no override", r.Override, r.Via)
		}
	}
	other := e.ok(e.sales, "write", verb.Args{"path": "general/x", "body": "Not one."}).Render()
	if strings.Contains(other, "allowed: your rank") {
		t.Errorf("a write a Grant allows says rank allowed it:\n%s", other)
	}
}
