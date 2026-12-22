package store

import (
	"context"
	"database/sql"
	"sort"
	"strconv"
	"testing"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/sqlite"
)

func prepared(t *testing.T) (*sql.Conn, time.Time) {
	t.Helper()
	conn := open(t)
	if _, err := Prepare(context.Background(), conn, false); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)
	if err := InsertPrincipal(context.Background(), conn, Principal{ID: "p1", Name: "finance-bot", Kind: KindBot, Rank: RankWorking,
		Purpose: "Keeps the ledger balanced.", CreatedAt: now}); err != nil {
		t.Fatal(err)
	}
	return conn, now
}

// matching is "kind:name" of every item an FTS5 expression matches, sorted,
// optionally of one kind.
func matching(t *testing.T, conn *sql.Conn, expr, kind string) []string {
	t.Helper()
	hits, err := MatchItems(context.Background(), conn, expr)
	if err != nil {
		t.Fatal(err)
	}
	ids := make([]int64, len(hits))
	for i, h := range hits {
		ids[i] = h.ID
	}
	entries, err := SearchEntries(context.Background(), conn, ids)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range entries {
		if kind == "" || e.Kind == kind {
			out = append(out, e.Kind+":"+e.Name)
		}
	}
	sort.Strings(out)
	return out
}

func agrees(t *testing.T, conn *sql.Conn) {
	t.Helper()
	diff, err := SearchIndexDiff(context.Background(), conn)
	if err != nil {
		t.Fatal(err)
	}
	if diff != "" {
		t.Fatalf("the index differs from a rebuild:\n%s", diff)
	}
}

// The index follows every write in the same transaction: a note is found
// by a word in its body, moves with its path and keeps the old one as
// extra, leaves on removal; tables, pointers, groups and bots are found by
// name and description; a source declared on a note is found with it.
func TestSearchFollowsEveryWrite(t *testing.T) {
	ctx := context.Background()
	conn, now := prepared(t)
	n, err := CreateNote(ctx, conn, Note{Path: "general/q3", Title: "Quarter", Body: "Revenues were running high.", Author: "p1"}, now)
	if err != nil {
		t.Fatal(err)
	}
	if got := matching(t, conn, `"revenu"* AND "running"`, ""); len(got) != 1 || got[0] != "note:general/q3" {
		t.Fatalf("by body: %v", got)
	}
	n.Path = "finance/q3"
	if n, err = UpdateNote(ctx, conn, n, 1, now); err != nil {
		t.Fatal(err)
	}
	if got := matching(t, conn, `{extra} : "general"`, "note"); len(got) != 1 || got[0] != "note:finance/q3" {
		t.Fatalf("the old path after a move: %v", got)
	}
	if _, err := InsertLink(ctx, conn, Link{FromKind: "note", FromKey: strconv.FormatInt(n.ID, 10), ToKind: "text", ToKey: "old pile: ops/security_FINAL_v5.md", DeclaredBy: "p1", DeclaredAt: now}); err != nil {
		t.Fatal(err)
	}
	if got := matching(t, conn, `"final v5"`, ""); len(got) != 1 {
		t.Fatalf("by a source: %v", got)
	}
	ids, err := MatchItemIDs(ctx, conn, `"ecurity_FIN"`, true)
	if err != nil || len(ids) != 1 {
		t.Fatalf("part of a source by trigram: %v %v", ids, err)
	}
	agrees(t, conn)
	n.Removed = true
	if _, err = SetNoteState(ctx, conn, n, 2, now); err != nil {
		t.Fatal(err)
	}
	if got := matching(t, conn, `"revenues"`, ""); len(got) != 0 {
		t.Fatalf("a removed note is still found: %v", got)
	}

	if err := RegisterTable(ctx, conn, TableRecord{Name: "fin_ledger", Area: "general", Description: "every revenue line", CreatedBy: "p1", CreatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if _, err := InsertPointer(ctx, conn, Pointer{Name: "pr-42", System: "github", Address: "https://example.com/pr/42", Area: "general", Description: "revenue fix", MadeAt: now}); err != nil {
		t.Fatal(err)
	}
	if got := matching(t, conn, `"revenue"`, ""); len(got) != 2 {
		t.Fatalf("table and pointer: %v", got)
	}
	if got := matching(t, conn, `"example com"`, ""); len(got) != 1 || got[0] != "pointer:pr-42" {
		t.Fatalf("a pointer by its address: %v", got)
	}
	if got := matching(t, conn, `"ledger"`, "bot"); len(got) != 1 || got[0] != "bot:finance-bot" {
		t.Fatalf("a bot by purpose: %v", got)
	}
	if got := matching(t, conn, `"everyone"`, "group"); len(got) != 1 {
		t.Fatalf("a group: %v", got)
	}
	if err := RenameTable(ctx, conn, "fin_ledger", "fin_book", "general"); err != nil {
		t.Fatal(err)
	}
	if got := matching(t, conn, `"fin book"`, "table"); len(got) != 1 {
		t.Fatalf("a renamed table: %v", got)
	}
	agrees(t, conn)
	if err := ForgetTable(ctx, conn, "fin_book"); err != nil {
		t.Fatal(err)
	}
	if got := matching(t, conn, `"revenue"`, "table"); len(got) != 0 {
		t.Fatalf("a dropped table: %v", got)
	}
	agrees(t, conn)
}

// A bot's SQL runs with trusted_schema off; a table registered then must
// still reach the index through its trigger.
func TestSearchTriggersRunWithAnUntrustedSchema(t *testing.T) {
	ctx := context.Background()
	conn, now := prepared(t)
	restore, err := sqlite.Harden(ctx, conn, false)
	if err != nil {
		t.Fatal(err)
	}
	defer restore()
	if err := RegisterTable(ctx, conn, TableRecord{Name: "leads", Description: "sales leads", CreatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if got := matching(t, conn, `"leads"`, ""); len(got) != 1 {
		t.Fatalf("got %v", got)
	}
}

// Row edits keep the row index equal to a rebuild, for tables with rowids,
// tables named by a key, and rowids out of the direct range.
func TestRowIndexFollowsEdits(t *testing.T) {
	ctx := context.Background()
	conn, _ := prepared(t)
	for _, q := range []string{
		`CREATE TABLE crm (id INTEGER PRIMARY KEY, name TEXT, email TEXT, amount REAL, at DATETIME)`,
		`CREATE TABLE codes (code TEXT PRIMARY KEY, label TEXT) WITHOUT ROWID`,
		`INSERT INTO crm VALUES (1, 'Ada Lovelace', 'ada@example.com', 12.5, '2026-01-02 03:04:05'), (2, 'Grace Hopper', 'grace@example.com', 0.1, NULL)`,
		`INSERT INTO codes VALUES ('A1', 'alpha'), ('B2', 'beta')`,
	} {
		if _, err := conn.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	if err := ReindexTable(ctx, conn, "crm"); err != nil {
		t.Fatal(err)
	}
	if err := ReindexTable(ctx, conn, "codes"); err != nil {
		t.Fatal(err)
	}
	agrees(t, conn)
	edits := []RowEdit{
		{Table: "crm", OldRowID: 1, NewRowID: 1, Old: []any{int64(1), "Ada Lovelace", "ada@example.com", 12.5, "2026-01-02 03:04:05"},
			New: []any{int64(1), "Ada King", "ada@example.com", 12.5, "2026-01-02 03:04:05"}},
		{Table: "crm", OldRowID: 2, Old: []any{int64(2), "Grace Hopper", "grace@example.com", 0.1, nil}},
		{Table: "crm", NewRowID: -5, New: []any{int64(-5), "Negative Nancy", nil, nil, nil}},
		{Table: "codes", Old: []any{"A1", "alpha"}, New: []any{"A1", "gamma"}},
	}
	for _, q := range []string{
		`UPDATE crm SET name = 'Ada King' WHERE id = 1`,
		`DELETE FROM crm WHERE id = 2`,
		`INSERT INTO crm (id, name) VALUES (-5, 'Negative Nancy')`,
		`UPDATE codes SET label = 'gamma' WHERE code = 'A1'`,
	} {
		if _, err := conn.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	if err := IndexRowEdits(ctx, conn, edits); err != nil {
		t.Fatal(err)
	}
	agrees(t, conn)

	counts, more, err := MatchRowsByTable(ctx, conn, `"nancy" OR "gamma"`, 100)
	if err != nil || more || len(counts) != 2 {
		t.Fatalf("counts %v %v %v", counts, more, err)
	}
	for _, c := range counts {
		ids, err := TopRowIDs(ctx, conn, []string{`"nancy"`, `"gamma"`}, c.TNo, 3)
		if err != nil || len(ids) != 1 {
			t.Fatalf("top rows %v %v", ids, err)
		}
		if n, more, err := CountTableRows(ctx, conn, `"nancy" OR "gamma"`, c.TNo, 10); err != nil || more || n != 1 {
			t.Fatalf("count rows %d %v %v", n, more, err)
		}
		if ok, err := RowHolds(ctx, conn, `"nancy" OR "gamma"`, ids[0]); err != nil || !ok {
			t.Fatalf("row holds %v %v", ok, err)
		}
		var name string
		if err := conn.QueryRowContext(ctx, `SELECT name FROM v_search_tables WHERE tno = ?`, c.TNo).Scan(&name); err != nil {
			t.Fatal(err)
		}
		row, ok, err := ReadIndexedRow(ctx, conn, name, ids[0])
		if err != nil || !ok {
			t.Fatalf("read back %s: %v %v", name, ok, err)
		}
		if name == "crm" && row.Values[1] != "Negative Nancy" {
			t.Fatalf("crm row %v", row.Values)
		}
		if name == "codes" && row.Values[1] != "gamma" {
			t.Fatalf("codes row %v", row.Values)
		}
	}

	if err := RenameTableIndex(ctx, conn, "codes", "labels"); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.ExecContext(ctx, `ALTER TABLE codes RENAME TO labels`); err != nil {
		t.Fatal(err)
	}
	agrees(t, conn)
	if _, err := conn.ExecContext(ctx, `DROP TABLE crm`); err != nil {
		t.Fatal(err)
	}
	if err := DropTableIndex(ctx, conn, "crm"); err != nil {
		t.Fatal(err)
	}
	agrees(t, conn)
}

// An older file is indexed whole by the migration: its notes with their
// sources and old paths, and the rows of its tables.
func TestSearchMigrationIndexesAnOlderFile(t *testing.T) {
	ctx := context.Background()
	conn := open(t)
	before := 0
	for _, m := range all {
		if m.version >= 120 {
			break
		}
		if _, err := conn.ExecContext(ctx, m.sql); err != nil {
			t.Fatal(err)
		}
		before = m.version
	}
	if err := MetaSet(ctx, conn, MetaSchemaVersion, strconv.Itoa(before)); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)
	if err := InsertPrincipal(ctx, conn, Principal{ID: "p1", Name: "ops-bot", Kind: KindBot, Rank: RankWorking, CreatedAt: now}); err != nil {
		t.Fatal(err)
	}
	n, err := CreateNote(ctx, conn, Note{Path: "general/runbook", Title: "Runbook", Body: "Restart the pager.", Author: "p1"}, now)
	if err != nil {
		t.Fatal(err)
	}
	n.Path = "ops/runbook"
	if _, err := UpdateNote(ctx, conn, n, 1, now); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`CREATE TABLE tickets (id INTEGER PRIMARY KEY, subject TEXT)`,
		`INSERT INTO tickets VALUES (1, 'pager is silent'), (2, 'printer jam')`,
	} {
		if _, err := conn.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	if err := RegisterTable(ctx, conn, TableRecord{Name: "tickets", Area: "general", CreatedBy: "p1", CreatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if _, err := Migrate(ctx, conn); err != nil {
		t.Fatal(err)
	}
	if got := matching(t, conn, `"pager"`, ""); len(got) != 1 || got[0] != "note:ops/runbook" {
		t.Fatalf("note after migration: %v", got)
	}
	if got := matching(t, conn, `"subject"`, "table"); len(got) != 1 {
		t.Fatalf("a table by its column after migration: %v", got)
	}
	counts, _, err := MatchRowsByTable(ctx, conn, `"pager"`, 10)
	if err != nil || len(counts) != 1 || counts[0].N != 1 {
		t.Fatalf("rows after migration: %v %v", counts, err)
	}
	agrees(t, conn)
}

func TestEntryTimeMatchesParseTime(t *testing.T) {
	for _, s := range []string{"2026-11-26T09:00:00.000Z", "2025-01-31T23:59:59.999Z", "2024-02-29T00:00:00.001Z", "2026-13-01T00:00:00.000Z", "2026-02-30T00:00:00.000Z", "garbage"} {
		got, gerr := entryTime(s)
		want, werr := ParseTime(s)
		if (gerr == nil) != (werr == nil) || !got.Equal(want) || got.Location() != want.Location() {
			t.Errorf("%q: entryTime %v %v, ParseTime %v %v", s, got, gerr, want, werr)
		}
	}
}
