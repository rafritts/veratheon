package find

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/rafritts/veratheon/internal/mcp/verb"
	"github.com/rafritts/veratheon/internal/store"
)

// bigScene adds to the scene what made find answer falsely at scale:
// crm_accounts, 3,000 rows that all say "overdue" and half "invoice", one
// of them the only thing holding "Tidebrook" and a sha; 80 notes by
// human saying "invoices overdue" and "handoff", so both words are
// common; tyrant's few handoff notes; and open threads on a note.
func bigScene(t *testing.T) *scene {
	s := newScene(t)
	s.Setup(func(ctx context.Context, conn *sql.Conn, now time.Time) error {
		if _, err := conn.ExecContext(ctx, `CREATE TABLE crm_accounts (id INTEGER PRIMARY KEY, name TEXT, notes TEXT, sha TEXT)`); err != nil {
			return err
		}
		var b strings.Builder
		b.WriteString(`INSERT INTO crm_accounts (name, notes, sha) VALUES `)
		for i := range 3000 {
			if i > 0 {
				b.WriteString(",")
			}
			name, notes, sha := fmt.Sprintf("Account %d", i), fmt.Sprintf("overdue %d", i), fmt.Sprintf("%040x", i*7919+1)
			if i%2 == 0 {
				notes = "invoice " + notes
			}
			if i == 1887 {
				name, sha = "Tidebrook Parcel", "a91f3e2b7c0d"+strings.Repeat("0", 28)
			}
			fmt.Fprintf(&b, "('%s', '%s', '%s')", name, notes, sha)
		}
		if _, err := conn.ExecContext(ctx, b.String()); err != nil {
			return err
		}
		if err := store.RegisterTable(ctx, conn, store.TableRecord{Name: "crm_accounts", Area: "crm", Description: "Accounts.", CreatedBy: store.TyrantID, CreatedAt: now}); err != nil {
			return err
		}
		for _, c := range []struct{ kind, anchor, body string }{
			{"note", "general/pipeline", "Is the forecast audited yet?"},
			{"note", "general/pipeline", "Quarterly audit of the pipeline numbers."},
			{"board", "", "Quarterly audit of the office plants."},
		} {
			if _, err := store.OpenThread(ctx, conn, store.Thread{AnchorKind: c.kind, Anchor: c.anchor},
				store.Comment{Kind: store.AgentComment, Author: store.TyrantID, Body: c.body, CreatedAt: now}); err != nil {
				return err
			}
		}
		return store.RebuildSearch(ctx, conn)
	})
	for i := range 80 {
		s.write(s.human, fmt.Sprintf("general/billing/run-%02d", i), "Billing run", "Invoices overdue after the run; handoff to finance.\n")
	}
	for _, n := range []int{2, 10, 1} {
		s.write(s.tyrant, fmt.Sprintf("general/handoffs/h-%d", n), fmt.Sprintf("Handoff to team %d", n), "Handoff notes for the next shift.\n")
	}
	s.write(s.tyrant, "general/by-hand", "Done by hand", "Handing over by hand.\n")
	return s
}

// A word only a row holds, beside words thousands of things hold, finds
// the row: it was "in nothing" when rows had to hold every word any row
// held and a word in no item had no rarity.
func TestRareRowWordIsFound(t *testing.T) {
	s := bigScene(t)
	text := s.find(s.tyrant, verb.Args{"q": "Tidebrook overdue invoices"}).Render()
	if o := hitOrder(text); len(o) == 0 || o[0] != "#crm_accounts" {
		t.Errorf("the row holding the rare word comes first: %v\n%s", o, text)
	}
	has(t, text, "Tidebrook 1", "#crm_accounts/1888", "[Tidebrook]")
	hasNot(t, text, "in nothing")

	// Filtered away, a word is said to be outside the filters, not in nothing.
	notes := s.find(s.tyrant, verb.Args{"q": "Tidebrook", "kind": "note"}).Render()
	has(t, notes, "only outside kind: Tidebrook", ": 1 hit")
	hasNot(t, notes, "in nothing")
}

// An identifier's start finds the identifier; a word is never read as a
// start.
func TestIdentifierStart(t *testing.T) {
	s := bigScene(t)
	text := s.find(s.tyrant, verb.Args{"q": "a91f3e2"}).Render()
	has(t, text, "(read as a91f3e2*)", "#crm_accounts/1888", "[a91f3e2b7c0d")
	zebra := s.find(s.tyrant, verb.Args{"q": "zebra"}).Render()
	has(t, zebra, "in nothing: zebra")
	hasNot(t, zebra, "read as")
}

// "In nothing" names what a word may still be in: a doc with too little
// text to search. And capital operators are named, not searched.
func TestNothingSaysWhatIsUnsearched(t *testing.T) {
	s := newScene(t)
	has(t, s.find(s.tyrant, verb.Args{"q": "zebra"}).Render(), "zebra (not searchable: 1 doc with little or no text)")
	has(t, s.find(s.tyrant, verb.Args{"q": "failover OR standby"}).Render(), "| OR is not read; use any=[…]")
}

// A word common in the workspace but rare among an author's notes narrows
// them: all of tyrant's handoffs are found, not only the note holding
// the rarer "handing".
func TestCommonWordNarrowsWithinFilters(t *testing.T) {
	s := bigScene(t)
	text := s.find(s.tyrant, verb.Args{"q": "handoff handing over", "author": "@tyrant"}).Render()
	has(t, text, "general/handoffs/h-1", "general/handoffs/h-2", "general/handoffs/h-10", "general/by-hand", "handoff 3")
	hasNot(t, text, "general/billing", "too common")
}

// A listing by author is notes and docs and the like; comments are counted
// and listed with kind=comment. sort=path groups by kind and orders numbers
// as numbers; -path reverses each group.
func TestAuthorListingAndPathSort(t *testing.T) {
	s := bigScene(t)
	list := s.find(s.tyrant, verb.Args{"author": "@tyrant", "sort": "path"}).Render()
	has(t, list, "comments left out (kind=comment lists them)")
	o := hitOrder(list)
	for _, c := range []struct{ a, b string }{
		{"general/by-hand", "general/handoffs/h-1"},
		{"general/handoffs/h-1", "general/handoffs/h-2"},
		{"general/handoffs/h-2", "general/handoffs/h-10"},
		{"general/standup", "#crm_accounts"},
		{"#crm_accounts", "#crm_customers"},
		{"#crm_customers", "pr-1042"},
	} {
		if i, j := indexOf(o, c.a), indexOf(o, c.b); i < 0 || j < 0 || i > j {
			t.Errorf("sort=path: %s before %s: %v", c.a, c.b, o)
		}
	}
	for _, h := range o {
		if strings.HasPrefix(h, "c") && strings.Trim(h[1:], "0123456789") == "" {
			t.Errorf("a listing by author listed comment %s: %v", h, o)
		}
	}
	back := hitOrder(s.find(s.tyrant, verb.Args{"author": "@tyrant", "sort": "-path"}).Render())
	if i, j, k := indexOf(back, "general/standup"), indexOf(back, "general/handoffs/h-10"), indexOf(back, "#crm_customers"); !(i < j && j < k) {
		t.Errorf("sort=-path: %v", back)
	}
	comments := s.find(s.tyrant, verb.Args{"author": "@tyrant", "kind": "comment"}).Render()
	if len(hitOrder(comments)) < 3 {
		t.Errorf("kind=comment lists the author's comments:\n%s", comments)
	}
}

func TestNaturalLess(t *testing.T) {
	for _, c := range [][2]string{{"h-2", "h-10"}, {"a", "b"}, {"run-09", "run-10"}, {"x1y2", "x1y10"}, {"h-2", "h-2a"}} {
		if !naturalLess(c[0], c[1]) || naturalLess(c[1], c[0]) {
			t.Errorf("%q before %q", c[0], c[1])
		}
	}
}

// Under a note, the line of an open thread on it that holds the words; a
// comment on a thing whose path holds a word ranks above one that does
// not.
func TestOpenThreadLinesAndAnchors(t *testing.T) {
	s := bigScene(t)
	text := s.find(s.tyrant, verb.Args{"q": "forecast"}).Render()
	has(t, text, "(open thread): Is the [forecast] audited yet?")
	o := hitOrder(s.find(s.tyrant, verb.Args{"q": "pipeline audit", "kind": "comment"}).Render())
	// c3 is on general/pipeline and says "audited"; c5 (board) and c1
	// (finance/q3-summary) say "audit"/"audited", while c4 holds both
	// "pipeline" and "audit" in its text.
	if len(o) != 4 || o[0] != "c4" || indexOf(o, "c3") > indexOf(o, "c5") || indexOf(o, "c3") > indexOf(o, "c1") {
		t.Errorf("comments holding the words, and on a thing whose path does, rank first: %v", o)
	}
}
