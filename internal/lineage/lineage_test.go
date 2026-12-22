package lineage

import (
	"context"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/refs"
	"github.com/rafritts/veratheon-tyrant/internal/sqlite"
	"github.com/rafritts/veratheon-tyrant/internal/store"
)

func TestPlanApplyShow(t *testing.T) {
	ctx := context.Background()
	db, err := sqlite.OpenWork(filepath.Join(t.TempDir(), "w.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	conn, _ := db.Conn(ctx)
	t.Cleanup(func() { conn.Close(); db.Close() })
	if _, err := store.Prepare(ctx, conn, false); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)
	if err := store.InsertPrincipal(ctx, conn, store.Principal{ID: "p", Name: "p", Kind: store.KindBot, Rank: store.RankWorking, CreatedAt: now}); err != nil {
		t.Fatal(err)
	}
	a, _ := store.InsertNote(ctx, conn, "g/a", "", "x", "p", now)
	b, _ := store.InsertNote(ctx, conn, "g/b", "", "x", "p", now)
	from := Thing{Kind: "note", Key: strconv.FormatInt(b.ID, 10)}
	rs := &refs.Resolver{Conn: conn}
	long := strings.Repeat("é", 400)
	p, err := MakePlan(ctx, conn, rs, from, []string{"g/a", "#g/a L1", "g/b", "#g/zz", long})
	if err != nil {
		t.Fatal(err)
	}
	if p.New != 3 || p.Self != 1 || p.Sources[1].AsText != "#g/zz names nothing; nearest #g/a" {
		t.Fatalf("%+v", p)
	}
	if n, err := Apply(ctx, conn, p, from, 1, "p", now); err != nil || n != 3 {
		t.Fatal(n, err)
	}
	again, _ := MakePlan(ctx, conn, rs, from, []string{"g/a"})
	if again.Stored != 3 || again.New != 0 || again.Total() != 3 {
		t.Fatalf("%+v", again)
	}
	sh, err := Show(ctx, conn, Thing{Kind: "note", Key: strconv.FormatInt(a.ID, 10)}, func(kind, name string) (bool, error) { return false, nil })
	if err != nil || sh.Line() != "a note you hold no Grant to read" {
		t.Fatal(sh, err)
	}
	if text := p.Sources[2].Thing.Key; len(text) > MaxText+len("…") || !strings.HasSuffix(text, "…") {
		t.Fatalf("long text is clipped on a rune boundary: %d bytes", len(text))
	}
}
