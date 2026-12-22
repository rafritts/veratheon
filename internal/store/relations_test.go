package store

import (
	"context"
	"strconv"
	"testing"
	"time"
)

func TestRelationBefore(t *testing.T) {
	for _, c := range []struct{ before, want string }{
		{"Archived: replaced by ", RelationReplacedBy},
		{"Superseded by: ", RelationReplacedBy},
		{"This note replaces ", RelationReplaces},
		{"Supersedes ", RelationReplaces},
		{"see ", ""},
		{"irreplaced by ", ""}, // the words must start a word
		{"", ""},
	} {
		if got := RelationBefore(c.before); got != c.want {
			t.Errorf("RelationBefore(%q) = %q, want %q", c.before, got, c.want)
		}
	}
}

// A file at 0120 has references without relations; upgrading it reads
// them from the notes' lines (migration 0121 and FillRelations).
func TestUpgradeFillsReplacedRelations(t *testing.T) {
	ctx := context.Background()
	conn := open(t)
	for _, m := range all {
		if m.version > 120 {
			break
		}
		if _, err := conn.ExecContext(ctx, m.sql); err != nil {
			t.Fatal(err)
		}
	}
	if err := MetaSet(ctx, conn, MetaSchemaVersion, strconv.Itoa(120)); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	if err := InsertPrincipal(ctx, conn, Principal{ID: "p_x", Name: "x", Kind: KindBot, Rank: RankWorking, CreatedAt: now}); err != nil {
		t.Fatal(err)
	}
	old, err := InsertNote(ctx, conn, "archive/refunds-2024", "Refunds (2024)", "# Refunds\nReplaced by #finance/refunds.\nSee #general/faq too.\n", "p_x", now)
	if err != nil {
		t.Fatal(err)
	}
	cur, err := InsertNote(ctx, conn, "finance/refunds", "Refunds", "# Refunds\nThis supersedes #archive/refunds-2024.\n", "p_x", now)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range []struct {
		note          int64
		written, name string
		line          int
	}{{old.ID, "#finance/refunds", "finance/refunds", 2}, {old.ID, "#general/faq", "general/faq", 3}, {cur.ID, "#archive/refunds-2024", "archive/refunds-2024", 2}} {
		if _, err := conn.ExecContext(ctx, `INSERT INTO v_refs (note_id, version, written, line, sigil, name, to_kind, to_key, handle, resolved)
			VALUES (?, 1, ?, ?, '#', ?, 'note', ?, '', 1)`, r.note, r.written, r.line, r.name, r.name); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := Prepare(ctx, conn, true); err != nil {
		t.Fatal(err)
	}
	got, err := Replacements(ctx, conn)
	if err != nil {
		t.Fatal(err)
	}
	want := []Replacement{
		{Path: "archive/refunds-2024", Name: "finance/refunds", Relation: RelationReplacedBy},
		{Path: "finance/refunds", Name: "archive/refunds-2024", Relation: RelationReplaces},
	}
	if len(got) != len(want) {
		t.Fatalf("replacements %+v, want %+v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("replacement %d: %+v, want %+v", i, got[i], want[i])
		}
	}
}
