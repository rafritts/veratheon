package store

import (
	"context"
	"strings"
	"testing"
	"time"
)

// A folder named in letters outside ASCII takes more bytes than
// characters; the prefix queries must compare characters with characters,
// or "général/" matches the wrong rows (and its own notes go missing).
func TestPrefixQueriesWithNonASCIIFolders(t *testing.T) {
	ctx := context.Background()
	conn := open(t)
	if _, err := Prepare(ctx, conn, false); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)
	if err := InsertPrincipal(ctx, conn, Principal{ID: "a", Name: "ant", Kind: KindBot, Rank: RankWorking, CreatedAt: now}); err != nil {
		t.Fatal(err)
	}
	paths := []string{"général/a", "général/sub/b", "générale/c", "généra/d", "日本/e", "日本語/f"}
	for _, p := range paths {
		if _, err := InsertNote(ctx, conn, p, "", "x", "a", now); err != nil {
			t.Fatal(err)
		}
		if _, err := CreateDoc(ctx, conn, Doc{Path: p + ".txt", Type: "text/plain", Size: 1, SHA256: strings.Repeat("a", 64), Author: "a"}, now); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct {
		folder string
		want   []string
	}{
		{"général/", []string{"général/a", "général/sub/b"}},
		{"généra", []string{"généra/d", "général/a", "général/sub/b", "générale/c"}},
		{"日本/", []string{"日本/e"}},
	} {
		notes, err := NoteInfosUnder(ctx, conn, c.folder)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, n := range notes {
			got = append(got, n.Path)
		}
		if strings.Join(got, ",") != strings.Join(c.want, ",") {
			t.Errorf("notes under %s: %v, want %v", c.folder, got, c.want)
		}
		docs, err := DocsUnder(ctx, conn, c.folder)
		if err != nil {
			t.Fatal(err)
		}
		got = nil
		for _, d := range docs {
			got = append(got, strings.TrimSuffix(d.Path, ".txt"))
		}
		if strings.Join(got, ",") != strings.Join(c.want, ",") {
			t.Errorf("docs under %s: %v, want %v", c.folder, got, c.want)
		}
	}
}
