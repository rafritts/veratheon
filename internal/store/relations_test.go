package store

import (
	"context"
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

func TestFillRelationsMarksReplacedNotes(t *testing.T) {
	ctx := context.Background()
	conn := open(t)
	if _, err := Prepare(ctx, conn, false); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	old, err := InsertNote(ctx, conn, "archive/refunds-2024", "Refunds (2024)", "# Refunds\nReplaced by #finance/refunds.\nSee #general/faq too.\n", TyrantID, now)
	if err != nil {
		t.Fatal(err)
	}
	cur, err := InsertNote(ctx, conn, "finance/refunds", "Refunds", "# Refunds\nThis supersedes #archive/refunds-2024.\n", TyrantID, now)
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
	if err := FillRelations(ctx, conn); err != nil {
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
