package store

import (
	"context"
	"testing"
)

// What open threads on a thing said, for find: open threads only, on the
// anchors asked, oldest first.
func TestOpenThreadSaid(t *testing.T) {
	ctx := context.Background()
	conn, now := prepared(t)
	open := func(anchor, body string) int64 {
		id, err := OpenThread(ctx, conn, Thread{AnchorKind: "row", Anchor: anchor},
			Comment{Kind: AgentComment, Author: TyrantID, Body: body, CreatedAt: now})
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	first := open("crm/7", "credit hold lifted")
	if _, err := AddComment(ctx, conn, Comment{Thread: first, Kind: AgentComment, Author: TyrantID, Body: "confirmed by finance", CreatedAt: now}); err != nil {
		t.Fatal(err)
	}
	done := open("crm/7", "an old question")
	if err := SetThreadState(ctx, conn, done, "done", now); err != nil {
		t.Fatal(err)
	}
	open("crm/8", "another row")
	got, err := OpenThreadSaid(ctx, conn, "row", []string{"crm/7", "crm/9"})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Body != "credit hold lifted" || got[1].Body != "confirmed by finance" || got[0].Thread != first {
		t.Fatalf("open thread comments on crm/7: %+v", got)
	}
	if got, err := OpenThreadSaid(ctx, conn, "note", []string{"crm/7"}); err != nil || len(got) != 0 {
		t.Fatalf("another kind's anchor: %v %v", got, err)
	}
	if got, err := OpenThreadSaid(ctx, conn, "row", nil); err != nil || got != nil {
		t.Fatalf("no anchors: %v %v", got, err)
	}
}
