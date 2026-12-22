package store

import (
	"context"
	"testing"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

// A move, a removal and a return are versions like any other, each with
// its event and why, and a removed note frees its path.
func TestNoteMovesRemovalsAndReturnsAreVersions(t *testing.T) {
	ctx := context.Background()
	conn := open(t)
	if _, err := Prepare(ctx, conn, false); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)
	if err := InsertPrincipal(ctx, conn, Principal{ID: "p1", Name: "w", Kind: KindBot, Rank: RankWorking, CreatedAt: now}); err != nil {
		t.Fatal(err)
	}
	n, err := CreateNote(ctx, conn, Note{Path: "general/a", Body: "one", Author: "p1", Why: "first draft"}, now)
	if err != nil {
		t.Fatal(err)
	}
	n.Path, n.Event, n.Why = "general/b", EventMove, ""
	if n, err = UpdateNote(ctx, conn, n, 1, now); err != nil {
		t.Fatal(err)
	}
	n.Removed, n.Event, n.Why = true, EventRemove, "obsolete"
	if n, err = SetNoteState(ctx, conn, n, 2, now); err != nil {
		t.Fatal(err)
	}
	if _, err := NoteByPath(ctx, conn, "general/b"); obs.CodeOf(err) != obs.NotFound {
		t.Fatalf("a removed note is hidden: %v", err)
	}
	if _, err := UpdateNote(ctx, conn, n, 3, now); obs.CodeOf(err) != obs.Conflict {
		t.Fatalf("a removed note is not updated as if live: %v", err)
	}
	gone, err := RemovedNoteByPath(ctx, conn, "general/b")
	if err != nil || gone.ID != n.ID || gone.Version != 3 || !gone.Removed {
		t.Fatalf("removed note: %+v %v", gone, err)
	}

	// Another note takes the free path; the first cannot come back there.
	if _, err := InsertNote(ctx, conn, "general/b", "", "other", "p1", now); err != nil {
		t.Fatal(err)
	}
	gone.Removed, gone.Event, gone.Author = false, EventRestore, "p1"
	if _, err := SetNoteState(ctx, conn, gone, 3, now); obs.CodeOf(err) != obs.Conflict {
		t.Fatalf("a path held by a live note: %v", err)
	}
	gone.Path = "general/c"
	back, err := SetNoteState(ctx, conn, gone, 3, now)
	if err != nil || back.Version != 4 {
		t.Fatalf("bring back: %+v %v", back, err)
	}

	vs, err := NoteVersions(ctx, conn, n.ID, 0, 10)
	if err != nil {
		t.Fatal(err)
	}
	want := []struct{ event, path, why string }{
		{EventCreate, "general/a", "first draft"}, {EventMove, "general/b", ""},
		{EventRemove, "general/b", "obsolete"}, {EventRestore, "general/c", ""},
	}
	if len(vs) != len(want) {
		t.Fatalf("%d versions: %+v", len(vs), vs)
	}
	for i, w := range want {
		if vs[i].Event != w.event || vs[i].Path != w.path || vs[i].Why != w.why {
			t.Errorf("version %d: %+v, want %+v", i+1, vs[i], w)
		}
	}
	if v3, _ := NoteVersion(ctx, conn, n.ID, 3); !v3.Removed || v3.Why != "obsolete" {
		t.Fatalf("version 3 removed the note: %+v", v3)
	}
}

func TestNoteBodiesContaining(t *testing.T) {
	ctx := context.Background()
	conn := open(t)
	if _, err := Prepare(ctx, conn, false); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)
	if err := InsertPrincipal(ctx, conn, Principal{ID: "p1", Name: "w", Kind: KindBot, Rank: RankWorking, CreatedAt: now}); err != nil {
		t.Fatal(err)
	}
	for path, body := range map[string]string{"b": "see #a", "c": "nothing", "d": "also #a here"} {
		if _, err := InsertNote(ctx, conn, path, "", body, "p1", now); err != nil {
			t.Fatal(err)
		}
	}
	gone, _ := InsertNote(ctx, conn, "e", "", "#a too", "p1", now)
	gone.Removed, gone.Event = true, EventRemove
	if _, err := SetNoteState(ctx, conn, gone, 1, now); err != nil {
		t.Fatal(err)
	}
	got, err := NoteBodiesContaining(ctx, conn, "#a")
	if err != nil || len(got) != 2 || got[0].Path != "b" || got[1].Path != "d" {
		t.Fatalf("live notes only, by path: %+v %v", got, err)
	}
}
