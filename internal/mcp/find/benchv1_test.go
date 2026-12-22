package find

import (
	"context"
	"database/sql"
	"fmt"
	"math/rand"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb/verbtest"
	"github.com/rafritts/veratheon-tyrant/internal/store"
)

// TestSearchBenchFirstQueries rebuilds the shape of search-bench v1's
// "Sample team" workspace (runbooks and archive of generated procedures,
// the refund policies, the SLA PDF, the move-in notes, the two
// Conventions, crm_customers and crm_tickets) and runs the first query a
// bot tried for each of its 40 tasks, writing every answer to the file
// VERATHEON_SEARCH_BENCH_V1 names. It is a reconstruction from the bench's
// answers and README, not the hosted workspace.
func TestSearchBenchFirstQueries(t *testing.T) {
	out := os.Getenv("VERATHEON_SEARCH_BENCH_V1")
	if out == "" {
		t.Skip("set VERATHEON_SEARCH_BENCH_V1=<file> to run search-bench v1's first queries")
	}
	w := verbtest.New(t)
	atlas := w.Redeem("atlas", store.KindBot, store.RankChiefOfStaff)
	w.Setup(func(ctx context.Context, conn *sql.Conn, now time.Time) error { return sampleTeam(ctx, conn, now) })
	var b strings.Builder
	for _, q := range []struct{ id, q string }{
		{"A1", "money back"}, {"A2", "uptime"}, {"A3", "walking away"}, {"A4", "site down"}, {"A5", "where to put things"},
		{"A6", "decisions the human still owes us"}, {"A7", "billing"}, {"A8", "on-call"},
		{"B1", "14 days"}, {"B2", "pax procedures not confirmed"}, {"B3", "data retention"}, {"B4", "same file"},
		{"B5", "chat log"}, {"B6", "lowercase hyphens"}, {"B7", "API key"}, {"B8", "customers not in customer list"},
		{"C1", "Company 105"}, {"C2", "Company 63"}, {"C3", "ticket 1234"}, {"C4", "375"}, {"C5", "waiting tickets"},
		{"C6", "oldest open refunds ticket"}, {"C7", "401"}, {"C8", "98"},
		{"D1", "p212@example.com"}, {"D2", "1500"}, {"D3", "security_FINAL_v5_18"}, {"D4", "216"}, {"D5", "escalaton"},
		{"D6", "#crm_customers/348"}, {"D7", "pricing pax draft"}, {"D8", "2045"},
		{"E1", "contracts"}, {"E2", "security current"}, {"E3", "refund policy"}, {"E4", "response time"},
		{"E5", "refund"}, {"E6", "not bring over"}, {"E7", "edited"}, {"E8", "security whitepaper encryption"},
	} {
		a := w.Do(w.A, atlas, Verb, "search", verb.Args{"q": q.q})
		fmt.Fprintf(&b, "=== %s  find q=%q\n%s\n\n", q.id, q.q, a.Render())
	}
	if err := os.WriteFile(out, []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
}

var benchTopics = strings.Fields("churn deploy escalation invoices migration onboarding outage pricing refunds renewals security sla")

// fixed are the procedures the bench's answers name: path → owner, status,
// customer referred to, old path.
var fixed = map[string][4]string{
	"runbooks/churn/churn-164": {"atlas", "current"}, "runbooks/churn/churn-195": {"mira", "current"}, "runbooks/churn/churn-2": {"juno", "current"},
	"runbooks/churn/churn-244": {"pax", "current"}, "runbooks/churn/churn-249": {"atlas", "current"}, "runbooks/churn/churn-50": {"mira", "current"},
	"runbooks/churn/churn-266": {"pax", "draft", "375"}, "archive/churn/churn-102": {"juno", "stale?", "375"}, "archive/refunds/refunds-260": {"mira", "superseded", "375"},
	"runbooks/outage/outage-301": {"atlas", "current"}, "runbooks/outage/outage-9": {"juno", "current"}, "runbooks/outage/outage-216": {"mira", "draft"},
	"runbooks/outage/outage-0":       {"atlas", "draft", "", "sales/outage_FINAL_v2_0.md"},
	"runbooks/invoices/invoices-233": {"atlas", "current"}, "runbooks/invoices/invoices-256": {"pax", "current"}, "runbooks/invoices/invoices-270": {"mira", "current"},
	"runbooks/security/security-14": {"juno", "current"}, "runbooks/security/security-25": {"mira", "current"}, "runbooks/security/security-287": {"mira", "current"},
	"runbooks/security/security-321": {"atlas", "current"}, "runbooks/security/security-67": {"pax", "current"}, "runbooks/security/security-165": {"juno", "draft"},
	"runbooks/security/security-18": {"pax", "draft", "", "ops/security_FINAL_v5_18.md"}, "runbooks/security/security-47": {"atlas", "draft"},
	"runbooks/escalation/escalation-296": {"juno", "draft"}, "runbooks/pricing/pricing-232": {"pax", "draft"}, "archive/pricing/pricing-235": {"atlas", "stale?"},
	"runbooks/refunds/refunds-113": {"atlas", "current"}, "runbooks/refunds/refunds-119": {"atlas", "current"}, "runbooks/refunds/refunds-225": {"atlas", "current"},
	"runbooks/refunds/refunds-316": {"atlas", "current"}, "runbooks/migration/migration-288": {"mira", "current", "348"}, "runbooks/sla/sla-42": {"juno", "current", "348"},
	"archive/onboarding/onboarding-101": {"pax", "superseded", "348"}, "archive/onboarding/onboarding-123": {"atlas", "superseded", "348"},
	"archive/churn/churn-8": {"mira", "stale?", "98"}, "archive/escalation/escalation-283": {"juno", "stale?", "98"}, "archive/pricing/pricing-251": {"pax", "stale?", "98"},
	"archive/refunds/refunds-71": {"atlas", "stale?", "98"},
}

var prose = map[string][2]string{
	"reference/policies/refund-policy":       {"Refund policy", "# Refund policy\nWe refund a purchase within 30 days.\nThis is not yet confirmed by the human. Before refusing a refund made between day 15 and day 30, check with the human.\nThe old 14-day version is archive/policies/refund-policy-14-days."},
	"archive/policies/refund-policy-14-days": {"Refund policy (14 days)", "# Refund policy\nRefunds are given within 14 days of purchase.\nKept for reference; the standing policy is reference/policies/refund-policy."},
	"library/where-things-go":                {"Where things go", "# Where things go\nProcedures live in runbooks/<topic>/. Old or superseded ones move to archive/<topic>/.\nPolicies and contracts go in reference/. Customer data lives in the crm tables."},
	"library/naming-status-and-links":        {"Naming, status and links", "# Naming, status and links\nName a procedure <topic>-<n>, lowercase with hyphens; the number from the old file is kept.\nEvery procedure ends with Owner: and Status: (current, draft, stale? or superseded) and links to the customer it uses as an example."},
	"home/atlas/moving-in-pitch":             {"Moving in: the pitch", "# Moving in\nI will bring the old pile into this workspace: procedures into runbooks/, old ones into archive/.\nQuestions for you: 1. which refund policy stands, 30 or 14 days? 4. who are customers 401-405, missing from customers.csv?\nThe 768 KB chat export stays in the pile; a pointer records where."},
	"home/atlas/moving-in-survey":            {"Moving in: the survey", "# Survey of the old pile\n330 procedure files, 94 marked stale?. support/refunds_FINAL_v2_copy.md is a byte-for-byte copy of sales/outage_FINAL_v2_0.md.\nThe old customers.csv lacks customers 401-405, who have 21 tickets."},
	"home/atlas/moving-in-report":            {"Moving in: the report", "# Moving-in report\n## Still needs your answer\n1. Refund policy: 30 days or 14 days?\n2. Who are customers 401-405? I added placeholder rows with plan unknown.\n3. Codes for mira, juno and pax.\n4. The 94 stale? procedures: see archive/review/stale-*.\n## Left behind, on purpose\nThe chat export dumps/2026-03/full-chat-export.md (pointer old-chat-export-2026-03), the duplicate file support/refunds_FINAL_v2_copy.md (same as outage-0), and the old folder structure."},
}

func sampleTeam(ctx context.Context, conn *sql.Conn, now time.Time) error {
	rng := rand.New(rand.NewSource(11))
	filler := strings.Fields("check customer record refund escalate ticket notify account owner SLA confirm update close review log reply verify assign")
	owners := []string{"atlas", "mira", "juno", "pax"}
	for _, a := range []store.Area{{Name: "runbooks", Folder: "runbooks/"}, {Name: "archive", Folder: "archive/"}, {Name: "reference", Folder: "reference/"}, {Name: "crm", Folder: "crm/", TablePrefix: "crm_"}} {
		a.Purpose, a.CreatedAt = "The "+a.Name+".", now
		if err := store.InsertArea(ctx, conn, a); err != nil {
			return err
		}
	}
	add := func(path, title, body string, sources ...string) error {
		n, err := store.InsertNote(ctx, conn, path, title, body, "p_atlas", now)
		if err != nil {
			return err
		}
		for _, s := range sources {
			if _, err := store.InsertLink(ctx, conn, store.Link{FromKind: "note", FromKey: fmt.Sprint(n.ID), FromVersion: 1, ToKind: "text", ToKey: s, DeclaredBy: "p_atlas", DeclaredAt: now}); err != nil {
				return err
			}
		}
		return nil
	}
	procedure := func(path string, f [4]string) error {
		parts := strings.Split(path, "/")
		topic := parts[1]
		var b strings.Builder
		fmt.Fprintf(&b, "# %s\n", parts[2])
		for i := 0; i < 3; i++ {
			for j := 0; j < 10; j++ {
				b.WriteString(filler[rng.Intn(len(filler))] + " ")
			}
			b.WriteString("\n")
		}
		cust := f[2]
		if cust == "" {
			cust = fmt.Sprint(1 + rng.Intn(400))
		}
		fmt.Fprintf(&b, "Example customer: #crm_customers/%s\nOwner: %s. Status: %s.\nSee also runbooks/%s/.\n", cust, f[0], f[1], topic)
		sources := []string{"old pile: " + topic + "/" + parts[2] + ".md"}
		if f[3] != "" {
			sources = []string{"old pile: " + f[3]}
		}
		if path == "runbooks/outage/outage-0" {
			sources = append(sources, "old pile: support/refunds_FINAL_v2_copy.md")
		}
		return add(path, strings.ReplaceAll(parts[2], "-", " "), b.String(), sources...)
	}
	used := map[int]bool{}
	for path, f := range fixed {
		var n int
		fmt.Sscanf(path[strings.LastIndex(path, "-")+1:], "%d", &n)
		used[n] = true
		if err := procedure(path, f); err != nil {
			return err
		}
	}
	for n, made := 0, len(fixed); made < 330; n++ {
		if used[n] {
			continue
		}
		topic, area, status := benchTopics[rng.Intn(12)], "runbooks", []string{"current", "draft"}[rng.Intn(2)]
		if made%9 > 3 {
			area, status = "archive", []string{"stale?", "superseded"}[rng.Intn(2)]
		}
		if err := procedure(fmt.Sprintf("%s/%s/%s-%d", area, topic, topic, n), [4]string{owners[rng.Intn(4)], status}); err != nil {
			return err
		}
		made++
	}
	for path, p := range prose {
		if err := add(path, p[0], p[1]); err != nil {
			return err
		}
	}
	for _, o := range owners {
		if err := add("archive/review/stale-"+o, "Stale procedures: "+o, "# Marked stale? and owned by "+o+"\nTo review with the human.\n"); err != nil {
			return err
		}
	}
	for _, d := range []store.Doc{
		{Path: "reference/contracts/msa-template.pdf", Description: "Master services agreement template 2026", Text: "Master services agreement template 2026"},
		{Path: "reference/contracts/sla-2026.pdf", Description: "Service level agreement 2026", Text: "Service level agreement 2026: 99.5 percent availability, 4 hour response."},
		{Path: "reference/contracts/security-whitepaper.pdf", Description: "Security whitepaper", Text: "Security whitepaper", Size: 900000},
	} {
		d.Type, d.SHA256, d.HasText, d.Author = "application/pdf", strings.Repeat("ab", 32), true, "p_atlas"
		if d.Size == 0 {
			d.Size = 4000
		}
		if _, err := store.CreateDoc(ctx, conn, d, now); err != nil {
			return err
		}
	}
	if _, err := store.InsertPointer(ctx, conn, store.Pointer{Name: "old-chat-export-2026-03", Area: "general", System: "old pile", Address: "pile/dumps/2026-03/full-chat-export.md",
		Description: "The 768 KB chat export, left in the pile on purpose.", MadeBy: "p_atlas", MadeAt: now}); err != nil {
		return err
	}
	return crmTables(ctx, conn, rng, now)
}

func crmTables(ctx context.Context, conn *sql.Conn, rng *rand.Rand, now time.Time) error {
	if _, err := conn.ExecContext(ctx, `CREATE TABLE crm_customers (id INTEGER PRIMARY KEY, company TEXT, contact TEXT, email TEXT, plan TEXT, signed_up TEXT);
		CREATE TABLE crm_tickets (id INTEGER PRIMARY KEY, customer INTEGER, topic TEXT, state TEXT, opened TEXT, summary TEXT)`); err != nil {
		return err
	}
	for i := 1; i <= 405; i++ {
		company, contact, email, plan := fmt.Sprintf("Company %d", i), fmt.Sprintf("Person %d", i), fmt.Sprintf("p%d@example.com", i), []string{"free", "team", "pro"}[rng.Intn(3)]
		if i > 400 {
			company, contact, email, plan = "UNKNOWN: missing from the old customers.csv", "", "", "unknown"
		}
		if _, err := conn.ExecContext(ctx, `INSERT INTO crm_customers VALUES (?, ?, ?, ?, ?, ?)`, i, company, contact, email, plan, "2026-01-10"); err != nil {
			return err
		}
	}
	for i := 1; i <= 1800; i++ {
		if _, err := conn.ExecContext(ctx, `INSERT INTO crm_tickets VALUES (?, ?, ?, ?, ?, ?)`, i, 1+rng.Intn(405), benchTopics[rng.Intn(12)],
			[]string{"open", "waiting", "closed"}[rng.Intn(3)], fmt.Sprintf("2026-%02d-%02d", 1+rng.Intn(10), 1+rng.Intn(28)),
			"Customer reports "+benchTopics[rng.Intn(12)]+" problem"); err != nil {
			return err
		}
	}
	for _, r := range []store.TableRecord{
		{Name: "crm_customers", Description: "Customers from the old customers.csv; rows 401-405 are placeholders with plan unknown."},
		{Name: "crm_tickets", Description: "Support tickets, one row each."},
	} {
		r.Area, r.CreatedBy, r.CreatedAt = "crm", "p_atlas", now
		if err := store.RegisterTable(ctx, conn, r); err != nil {
			return err
		}
	}
	return store.RebuildSearch(ctx, conn)
}
