package store

import (
	"context"
	"testing"
	"time"
)

func TestAddedQueueCountsAndSentBackItems(t *testing.T) {
	conn := open(t)
	ctx := context.Background()
	if _, err := Prepare(ctx, conn, false); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 11, 28, 9, 0, 0, 0, time.UTC)
	for _, q := range []string{"review", "outreach", "writing"} {
		if err := InsertQueue(ctx, conn, Queue{Name: q, LeaseMinutes: 30, Attempts: 2, CreatedBy: "p_keeper", CreatedAt: now}); err != nil {
			t.Fatal(err)
		}
	}
	add := func(queue, by string, parent int64) int64 {
		id, err := InsertQueueItem(ctx, conn, QueueItem{Queue: queue, Payload: "x", ReadyAt: now, ParentID: parent, JourneyID: 1, AddedBy: by, AddedAt: now})
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	set := func(id int64, state string, lease time.Time) {
		it, err := QueueItemByID(ctx, conn, id)
		if err != nil {
			t.Fatal(err)
		}
		it.State, it.TakenBy, it.LeaseUntil, it.FinishedAt = state, "p_scout", lease, now
		if err := SaveQueueItem(ctx, conn, it); err != nil {
			t.Fatal(err)
		}
	}
	v1, v2 := add("review", "p_sales", 0), add("review", "p_sales", 0)
	add("review", "p_sales", 0)
	set(v1, "done", time.Time{})
	set(v2, "taken", now.Add(-time.Minute)) // lapsed: waiting again
	o1 := add("outreach", "p_tyrant", v1)
	o2 := add("outreach", "p_tyrant", v1)
	set(o1, "done", time.Time{})
	set(o2, "done", time.Time{})
	add("review", "p_writer", o1)  // o1 sent back to review
	add("writing", "p_writer", o2) // o2 passed on, not back

	got, err := AddedQueueCounts(ctx, conn, now, "p_sales")
	if err != nil {
		t.Fatal(err)
	}
	if c := got["review"]; len(got) != 1 || c.Done != 1 || c.Waiting != 2 || c.Taken != 0 {
		t.Errorf("p_sales added: %+v", got)
	}
	back, err := SentBackItems(ctx, conn, []int64{v1, o1, o2})
	if err != nil {
		t.Fatal(err)
	}
	if len(back) != 1 || !back[o1] {
		t.Errorf("sent back: %v, want only %d", back, o1)
	}
}
