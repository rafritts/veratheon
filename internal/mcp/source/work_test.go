package source

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/note"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/store"
)

// find once printed #queues/outreach/14 for a queue item, and
// note op=write sources=["#queues/outreach/14"] kept it as plain text,
// saying it named nothing. Every reference find prints is a source, and a
// reader without a Grant on it is told it exists, never what it is.
func TestEveryReferenceFindPrintsIsASource(t *testing.T) {
	s := newScene(t)
	var item, issue int64
	s.Setup(func(ctx context.Context, conn *sql.Conn, now time.Time) error {
		if _, err := conn.ExecContext(ctx, `CREATE TABLE general_leads (id INTEGER PRIMARY KEY, name TEXT)`); err != nil {
			return err
		}
		if err := store.RegisterTable(ctx, conn, store.TableRecord{Name: "general_leads", Area: "general", CreatedBy: "p_sales-bot", CreatedAt: now}); err != nil {
			return err
		}
		if _, err := store.CreateDoc(ctx, conn, store.Doc{Path: "general/q3.pdf", Type: "application/pdf", Size: 10,
			SHA256: strings.Repeat("d", 64), Author: "p_sales-bot"}, now); err != nil {
			return err
		}
		if err := store.InsertQueue(ctx, conn, store.Queue{Name: "outreach", LeaseMinutes: 30, Attempts: 3, CreatedBy: "p_sales-bot", CreatedAt: now}); err != nil {
			return err
		}
		if err := store.InsertGrant(ctx, conn, store.Grant{PrincipalID: "p_sales-bot", Level: "read", OnKind: "folder", Target: "queues/outreach/", MadeAt: now}); err != nil {
			return err
		}
		var err error
		if item, err = store.InsertQueueItem(ctx, conn, store.QueueItem{Queue: "outreach", Title: "Kestrel Couriers", Payload: "{}", ReadyAt: now, AddedBy: "p_sales-bot", AddedAt: now}); err != nil {
			return err
		}
		issue, err = store.InsertIssue(ctx, conn, store.Issue{Title: "Duplicate lead", OpenedBy: "p_sales-bot", OpenedAt: now},
			store.IssueEvent{At: now, Principal: "p_sales-bot", Kind: store.IssueOpened})
		return err
	})
	s.ok(s.sales, note.Verb, "write", verb.Args{"path": "general/template", "body": "Dear …"})
	itemRef := fmt.Sprintf("#queues/outreach/%d", item)
	issueRef := fmt.Sprintf("#issues/%d", issue)
	// A trace shows five links a step, so the seven go on two notes.
	w := s.ok(s.sales, note.Verb, "write", verb.Args{"path": "general/draft", "body": "Draft for " + itemRef + ".",
		"sources": []any{"#general/q3.pdf", "#general_leads", "#general_leads/1", issueRef, itemRef}})
	has(t, w.Render(), "sources: 5 declared", "references: #queues/outreach/1 found")
	hasNot(t, w.Render(), "plain text", "names nothing")
	w = s.ok(s.sales, note.Verb, "write", verb.Args{"path": "general/plan", "body": "The plan.", "sources": []any{"#general/template", "#queues/outreach"}})
	has(t, w.Render(), "sources: 2 declared")
	hasNot(t, w.Render(), "plain text", "names nothing")

	tr := s.ok(s.sales, Verb, "trace", verb.Args{"item": "general/draft"}).Render()
	has(t, tr, "made from (5 links):", "general/q3.pdf (doc)", "general_leads (table)", "general_leads/1 (row)",
		fmt.Sprintf("issues/%d (issue · open)", issue), fmt.Sprintf("queues/outreach/%d (item · waiting)", item))
	has(t, s.ok(s.sales, Verb, "trace", verb.Args{"item": "general/plan"}).Render(), "general/template (note)", "queues/outreach (queue)")

	// finance-bot reads general/ but holds no Grant on queues/outreach/.
	other := s.ok(s.finance, Verb, "trace", verb.Args{"item": "general/draft"}).Render()
	has(t, other, "an item you hold no Grant to read")
	hasNot(t, other, "Kestrel", "queues/outreach")
	other = s.ok(s.finance, Verb, "trace", verb.Args{"item": "general/plan"}).Render()
	has(t, other, "a queue you hold no Grant to read")
	hasNot(t, other, "queues/outreach")
}

// A guest is shown only what its Grants open. A guest that reads general/
// and nothing else traces a note made from an issue, a queue and an item,
// and is told each exists and what kind it is: no number, name or state.
// Work is never made from anything (v_links.from_kind is note, doc or
// table), so used by can hold no issue, queue or item; the trace of the
// note's own source shows the note that used it.
func TestAGuestTracesWorkSourcesHidden(t *testing.T) {
	s := newScene(t)
	guest := s.Redeem("visiting-agent", store.KindGuest, store.RankNone)
	var item, issue int64
	s.Setup(func(ctx context.Context, conn *sql.Conn, now time.Time) error {
		if err := store.InsertGrant(ctx, conn, store.Grant{PrincipalID: "p_visiting-agent", Level: "read", OnKind: "area", Target: "general", MadeAt: now}); err != nil {
			return err
		}
		if err := store.InsertQueue(ctx, conn, store.Queue{Name: "outreach", LeaseMinutes: 30, Attempts: 3, CreatedBy: "p_sales-bot", CreatedAt: now}); err != nil {
			return err
		}
		var err error
		if item, err = store.InsertQueueItem(ctx, conn, store.QueueItem{Queue: "outreach", Title: "Kestrel Couriers", Payload: "{}", ReadyAt: now, AddedBy: "p_sales-bot", AddedAt: now}); err != nil {
			return err
		}
		issue, err = store.InsertIssue(ctx, conn, store.Issue{Title: "Duplicate lead", OpenedBy: "p_sales-bot", OpenedAt: now},
			store.IssueEvent{At: now, Principal: "p_sales-bot", Kind: store.IssueOpened})
		return err
	})
	s.ok(s.sales, note.Verb, "write", verb.Args{"path": "general/brief", "body": "The brief."})
	s.ok(s.sales, note.Verb, "write", verb.Args{"path": "general/draft", "body": "The draft.",
		"sources": []any{fmt.Sprintf("#issues/%d", issue), "#queues/outreach", fmt.Sprintf("#queues/outreach/%d", item), "#general/brief"}})

	for _, c := range []struct {
		item string
		has  []string
	}{
		{"general/draft", []string{"made from (4 links):", "an issue you hold no Grant to read", "a queue you hold no Grant to read",
			"an item you hold no Grant to read", "general/brief (note)"}},
		{"general/brief", []string{"used by (1 link):", "general/draft (note)"}},
	} {
		tr := s.ok(guest, Verb, "trace", verb.Args{"item": c.item, "depth": 2}).Render()
		has(t, tr, c.has...)
		hasNot(t, tr, "issues/", "queues/", "outreach", "Kestrel", "Duplicate", "waiting", "open")
	}
}
