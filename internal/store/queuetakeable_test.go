package store

import (
	"context"
	"testing"
	"time"
)

// QueueTakeable must agree with what a take hands over (NextQueueItems)
// and with the soonest moment the counts know (AllQueueCounts), item
// state by item state, so a waiting take's read check never drifts from
// the take.
func TestQueueTakeableAgreesWithTheTakeAndTheCounts(t *testing.T) {
	now := time.Date(2026, 11, 28, 9, 0, 0, 0, time.UTC)
	type item struct {
		state    string
		ready    time.Time
		lease    time.Time
		attempts int
	}
	cases := []struct {
		name    string
		items   []item
		ready   bool
		soonest time.Time
	}{
		{"empty", nil, false, time.Time{}},
		{"waiting and ready", []item{{state: "waiting", ready: now}}, true, time.Time{}},
		{"waiting for later", []item{{state: "waiting", ready: now.Add(time.Hour)}}, false, now.Add(time.Hour)},
		{"live lease", []item{{state: "taken", ready: now, lease: now.Add(10 * time.Minute), attempts: 1}}, false, now.Add(10 * time.Minute)},
		{"lapsed lease, attempts to spare", []item{{state: "taken", ready: now, lease: now.Add(-time.Second), attempts: 1}}, true, time.Time{}},
		{"lapsed lease ending exactly now", []item{{state: "taken", ready: now, lease: now, attempts: 1}}, true, time.Time{}},
		{"lapsed lease, attempts spent: bound for the stuck pile", []item{{state: "taken", ready: now, lease: now.Add(-time.Second), attempts: 2}}, false, time.Time{}},
		{"soonest of a lease and a later item", []item{
			{state: "taken", ready: now, lease: now.Add(20 * time.Minute), attempts: 1},
			{state: "waiting", ready: now.Add(5 * time.Minute)},
			{state: "stuck", ready: now},
			{state: "done", ready: now},
		}, false, now.Add(5 * time.Minute)},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			conn := open(t)
			ctx := context.Background()
			if _, err := Prepare(ctx, conn, false); err != nil {
				t.Fatal(err)
			}
			if err := InsertQueue(ctx, conn, Queue{Name: "vetting", LeaseMinutes: 30, Attempts: 2, CreatedBy: "p_keeper", CreatedAt: now}); err != nil {
				t.Fatal(err)
			}
			if err := InsertQueue(ctx, conn, Queue{Name: "other", LeaseMinutes: 30, Attempts: 2, CreatedBy: "p_keeper", CreatedAt: now}); err != nil {
				t.Fatal(err)
			}
			// Another queue's ready item never counts.
			if _, err := InsertQueueItem(ctx, conn, QueueItem{Queue: "other", Payload: "x", ReadyAt: now, JourneyID: 1, AddedBy: "p_sales", AddedAt: now}); err != nil {
				t.Fatal(err)
			}
			for _, it := range c.items {
				id, err := InsertQueueItem(ctx, conn, QueueItem{Queue: "vetting", Payload: "x", ReadyAt: it.ready, JourneyID: 1, AddedBy: "p_sales", AddedAt: now})
				if err != nil {
					t.Fatal(err)
				}
				qi, err := QueueItemByID(ctx, conn, id)
				if err != nil {
					t.Fatal(err)
				}
				qi.State, qi.LeaseUntil, qi.Attempts = it.state, it.lease, it.attempts
				if it.state == "taken" {
					qi.TakenBy, qi.TakenAt = "p_scout", now.Add(-time.Hour)
				}
				if err := SaveQueueItem(ctx, conn, qi); err != nil {
					t.Fatal(err)
				}
			}

			ready, soonest, err := QueueTakeable(ctx, conn, "vetting", now, 2)
			if err != nil {
				t.Fatal(err)
			}
			if ready != c.ready || !soonest.Equal(c.soonest) {
				t.Errorf("QueueTakeable = %v, %v; want %v, %v", ready, soonest, c.ready, c.soonest)
			}
			next, err := NextQueueItems(ctx, conn, "vetting", now, 2, 20)
			if err != nil {
				t.Fatal(err)
			}
			if (len(next) > 0) != ready {
				t.Errorf("a take would hand out %d items, the check says takeable=%v", len(next), ready)
			}
			all, err := AllQueueCounts(ctx, conn, now, "vetting")
			if err != nil {
				t.Fatal(err)
			}
			counts := all["vetting"]
			if (counts.Waiting > 0) != ready {
				t.Errorf("the counts say %d waiting, the check says takeable=%v", counts.Waiting, ready)
			}
			if !ready {
				var want time.Time
				if counts.Taken > 0 {
					want = counts.SoonestLeaseEnd
				}
				if counts.Later > 0 && (want.IsZero() || counts.NextLater.Before(want)) {
					want = counts.NextLater
				}
				if !soonest.Equal(want) {
					t.Errorf("soonest %v, the counts know %v", soonest, want)
				}
			}
		})
	}
}
