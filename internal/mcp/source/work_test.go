package source

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/rafritts/veratheon/internal/mcp/note"
	"github.com/rafritts/veratheon/internal/mcp/verb"
	"github.com/rafritts/veratheon/internal/store"
)

// Every reference find prints is a source and traces cleanly.
func TestEveryReferenceFindPrintsIsASource(t *testing.T) {
	s := newScene(t)
	var item, issue int64
	s.Setup(func(ctx context.Context, conn *sql.Conn, now time.Time) error {
		if _, err := conn.ExecContext(ctx, `CREATE TABLE general_leads (id INTEGER PRIMARY KEY, name TEXT)`); err != nil {
			return err
		}
		if err := store.RegisterTable(ctx, conn, store.TableRecord{Name: "general_leads", Area: "general", CreatedBy: store.TyrantID, CreatedAt: now}); err != nil {
			return err
		}
		if _, err := store.CreateDoc(ctx, conn, store.Doc{Path: "general/q3.pdf", Type: "application/pdf", Size: 10,
			SHA256: strings.Repeat("d", 64), Author: store.TyrantID}, now); err != nil {
			return err
		}
		if err := store.InsertQueue(ctx, conn, store.Queue{Name: "outreach", LeaseMinutes: 30, Attempts: 3, CreatedBy: store.TyrantID, CreatedAt: now}); err != nil {
			return err
		}
		var err error
		if item, err = store.InsertQueueItem(ctx, conn, store.QueueItem{Queue: "outreach", Title: "Kestrel Couriers", Payload: "{}", ReadyAt: now, AddedBy: store.TyrantID, AddedAt: now}); err != nil {
			return err
		}
		issue, err = store.InsertIssue(ctx, conn, store.Issue{Title: "Duplicate lead", OpenedBy: store.TyrantID, OpenedAt: now},
			store.IssueEvent{At: now, Principal: store.TyrantID, Kind: store.IssueOpened})
		return err
	})
	s.ok(s.tyrant, note.Verb, "write", verb.Args{"path": "general/template", "body": "Dear …"})
	itemRef := fmt.Sprintf("#queues/outreach/%d", item)
	issueRef := fmt.Sprintf("#issues/%d", issue)
	// A trace shows five links a step, so the seven go on two notes.
	w := s.ok(s.tyrant, note.Verb, "write", verb.Args{"path": "general/draft", "body": "Draft for " + itemRef + ".",
		"sources": []any{"#general/q3.pdf", "#general_leads", "#general_leads/1", issueRef, itemRef}})
	has(t, w.Render(), "sources: 5 declared", "references: #queues/outreach/1 found")
	hasNot(t, w.Render(), "plain text", "names nothing")
	w = s.ok(s.tyrant, note.Verb, "write", verb.Args{"path": "general/plan", "body": "The plan.", "sources": []any{"#general/template", "#queues/outreach"}})
	has(t, w.Render(), "sources: 2 declared")
	hasNot(t, w.Render(), "plain text", "names nothing")

	tr := s.ok(s.tyrant, Verb, "trace", verb.Args{"item": "general/draft"}).Render()
	has(t, tr, "made from (5 links):", "general/q3.pdf (doc)", "general_leads (table)", "general_leads/1 (row)",
		fmt.Sprintf("issues/%d (issue · open)", issue), fmt.Sprintf("queues/outreach/%d (item · waiting)", item))
	has(t, s.ok(s.tyrant, Verb, "trace", verb.Args{"item": "general/plan"}).Render(), "general/template (note)", "queues/outreach (queue)")
}
