package find

import (
	"context"
	"database/sql"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/note"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb/verbtest"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

var update = flag.Bool("update", false, "rewrite the golden files in testdata/")

// maxFindBytes is the most text a find answer may be: a page of hits with
// their lines and calls.
const maxFindBytes = 7000

type scene struct {
	*verbtest.World
	sales, finance, librarian workspace.Credential
}

// newScene: finance-bot keeps finance/, which sales-bot cannot read; both
// write in general/; a table, its rows, a pointer and a Convention mention
// revenue too.
func newScene(t *testing.T) *scene {
	w := verbtest.New(t)
	s := &scene{World: w,
		sales:     w.Redeem("sales-bot", store.KindBot, store.RankWorking),
		finance:   w.Redeem("finance-bot", store.KindBot, store.RankWorking),
		librarian: w.Redeem("keeper", store.KindBot, store.RankLibrarian)}
	w.Setup(func(ctx context.Context, conn *sql.Conn, now time.Time) error {
		for _, err := range []error{
			store.InsertArea(ctx, conn, store.Area{Name: "finance", Purpose: "Money.", Folder: "finance/", TablePrefix: "fin_", CreatedAt: now}),
			store.InsertArea(ctx, conn, store.Area{Name: "crm", Purpose: "Customers.", Folder: "crm/", TablePrefix: "crm_", CreatedAt: now}),
			store.SetCustodian(ctx, conn, "folder", "finance/", "p_finance-bot", now),
			store.InsertGrant(ctx, conn, store.Grant{PrincipalID: "p_finance-bot", Level: "write", OnKind: "area", Target: "finance", MadeAt: now}),
			store.InsertGrant(ctx, conn, store.Grant{PrincipalID: "p_sales-bot", Level: "write", OnKind: "area", Target: "crm", MadeAt: now}),
			store.InsertGrant(ctx, conn, store.Grant{Group: "everyone", Level: "read", OnKind: "table", Target: "fin_ledger", MadeAt: now}),
		} {
			if err != nil {
				return err
			}
		}
		if _, err := store.InsertPointer(ctx, conn, store.Pointer{Name: "pr-1042", System: "github", Address: "https://example.com/pr/1042",
			Area: "general", Description: "Fixes the revenue rounding.", MadeBy: "p_sales-bot", MadeAt: now}); err != nil {
			return err
		}
		for _, q := range []string{
			`CREATE TABLE fin_ledger (id INTEGER PRIMARY KEY, month TEXT, line TEXT)`,
			`INSERT INTO fin_ledger (month, line) VALUES ('2026-01', 'revenue from renewals'), ('2026-02', 'refund to Northwind')`,
			`CREATE TABLE fin_secret (id INTEGER PRIMARY KEY, note TEXT)`,
			`INSERT INTO fin_secret (note) VALUES ('revenue target is secret')`,
			`CREATE TABLE crm_customers (id INTEGER PRIMARY KEY, company TEXT, contact TEXT, email TEXT, plan TEXT)`,
			`INSERT INTO crm_customers (id, company, contact, email, plan) VALUES
				(105, 'Company 105', 'Person 105', 'p105@example.com', 'pro'),
				(212, 'Company 212', 'Person 212', 'p212@example.com', 'free'),
				(213, 'Company 213', 'Person 213', 'p213@example.com', 'team'),
				(214, 'Company 214', 'Person 214', 'p214@example.com', 'team')`,
		} {
			if _, err := conn.ExecContext(ctx, q); err != nil {
				return err
			}
		}
		for _, t := range []store.TableRecord{
			{Name: "fin_ledger", Area: "finance", Description: "Every revenue line, by month.", CreatedBy: "p_finance-bot", CreatedAt: now},
			{Name: "fin_secret", Area: "finance", Description: "Targets.", CreatedBy: "p_finance-bot", CreatedAt: now},
			{Name: "crm_customers", Area: "crm", Description: "Our customers.", CreatedBy: "p_sales-bot", CreatedAt: now},
		} {
			if err := store.RegisterTable(ctx, conn, t); err != nil {
				return err
			}
		}
		if _, err := store.CreateDoc(ctx, conn, store.Doc{Path: "finance/whitepaper.pdf", Type: "application/pdf", Size: 900000,
			SHA256: strings.Repeat("ab", 32), Description: "Security whitepaper", Text: "Security whitepaper", HasText: true, Author: "p_finance-bot"}, now); err != nil {
			return err
		}
		if _, err := store.CreateDoc(ctx, conn, store.Doc{Path: "general/sla-2026.pdf", Type: "application/pdf", Size: 4000,
			SHA256: strings.Repeat("cd", 32), Description: "Service level agreement 2026", Text: "Availability: 99.5 percent.\nResponse within 4 hours.", HasText: true, Author: "p_sales-bot"}, now); err != nil {
			return err
		}
		if _, err := store.OpenThread(ctx, conn, store.Thread{AnchorKind: "note", Anchor: "finance/q3-summary"},
			store.Comment{Kind: store.BotComment, Author: "p_finance-bot", Body: "Is the renewals figure audited?", CreatedAt: now}); err != nil {
			return err
		}
		if _, err := store.OpenThread(ctx, conn, store.Thread{AnchorKind: "board"},
			store.Comment{Kind: store.BotComment, Author: "p_sales-bot", Body: "Northwind renewal call moved to Friday.", CreatedAt: now}); err != nil {
			return err
		}
		if _, err := store.FileDesk(ctx, conn, store.DeskRequest{FiledBy: "p_finance-bot", Ask: "Need the audited renewals export", Why: "quarter close", FiledAt: now}); err != nil {
			return err
		}
		if _, err := store.FileDesk(ctx, conn, store.DeskRequest{FiledBy: "p_sales-bot", Ask: "Please add a Northwind contact table", FiledAt: now}); err != nil {
			return err
		}
		if err := store.InsertGroup(ctx, conn, "renewals-team", "Chases every renewal before it lapses.", now); err != nil {
			return err
		}
		// Setup writes past the verbs, so the index is built after it.
		return store.RebuildSearch(ctx, conn)
	})
	s.write(s.finance, "finance/q3-summary", "Q3 summary", "# Q3\nRevenue rose 12% on renewals.\n")
	s.Clock.Advance(time.Hour)
	s.write(s.sales, "general/pipeline", "Pipeline", "# Pipeline\nNorthwind is close.\nRevenue forecast is flat.\nOwner: sales-bot\n")
	s.write(s.sales, "home/sales-bot/standup", "Standup", "Nothing about money here.\n")
	s.write(s.librarian, note.ConventionsFolder+"escalation", "Escalation", "# Escalation\nAn on-call bot escalates within one hour.\n")
	s.Clock.Advance(time.Minute)
	return s
}

func (s *scene) write(cred workspace.Credential, path, title, body string) {
	s.T.Helper()
	verbtest.Want(s.T, s.Do(s.A, cred, note.Verb, "write", verb.Args{"path": path, "title": title, "body": body}), obs.OK)
}

func (s *scene) find(cred workspace.Credential, args verb.Args) answer.Answer {
	s.T.Helper()
	a := s.Do(s.A, cred, Verb, "search", args)
	if n := len(a.Render()); n > maxFindBytes {
		s.T.Errorf("find answered %d bytes, over the %d budget:\n%s", n, maxFindBytes, a.Render())
	}
	if again := s.Do(s.B, cred, Verb, "search", args); again.Render() != a.Render() {
		s.T.Errorf("the same state must give the same text:\n%s\n---\n%s", a.Render(), again.Render())
	}
	return a
}

func golden(t *testing.T, name, got string) {
	t.Helper()
	got = verbtest.Scrub(got) + "\n"
	path := filepath.Join("testdata", name+".golden")
	if *update {
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v (run with -update to create it)", err)
	}
	if string(want) != got {
		t.Fatalf("%s drifted; run with -update if intended.\n--- got\n%s--- want\n%s", path, got, want)
	}
}

func has(t *testing.T, text string, wants ...string) {
	t.Helper()
	for _, w := range wants {
		if !strings.Contains(text, w) {
			t.Errorf("missing %q in:\n%s", w, text)
		}
	}
}

func hasNot(t *testing.T, text string, nots ...string) {
	t.Helper()
	for _, n := range nots {
		if strings.Contains(text, n) {
			t.Errorf("must not contain %q:\n%s", n, text)
		}
	}
}
