package queue

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/grants"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// plateQueues is the most queues the plate names on each line.
const plateQueues = 4

// plateDoneMeans is how much of a queue's description the plate shows
// under work waiting: a vetter found the process only in a note nothing
// pointed to, while the queue's description held it.
const plateDoneMeans = 200

// Plate is the briefing's block on queues: the items the bot holds, the
// queues it may take from with work waiting, and the stuck piles of the
// queues it manages. It is "" when there is nothing to say. Nobody is
// woken when work arrives, so this and queue op=list are how a bot learns
// of it. It decides Grants recording nothing: a briefing has no
// transaction.
func Plate(ctx context.Context, conn *sql.Conn, who workspace.Caller, now time.Time) (string, []answer.Call, error) {
	if who.ID == "" {
		return "", nil, nil
	}
	gw := grants.Who{ID: who.ID, Name: who.Name, Kind: who.Kind, Rank: who.Rank, Groups: who.Groups}
	all, err := store.Queues(ctx, conn)
	if err != nil || len(all) == 0 {
		return "", nil, err
	}
	counts, err := store.AllQueueCounts(ctx, conn, now, "")
	if err != nil {
		return "", nil, err
	}
	var lines []string
	var calls []answer.Call
	held, err := store.HeldQueueItems(ctx, conn, who.ID)
	if err != nil {
		return "", nil, err
	}
	if len(held) > 0 {
		soonest := held[0].LeaseUntil
		var ids []string
		for k, it := range held {
			if it.LeaseUntil.Before(soonest) {
				soonest = it.LeaseUntil
			}
			if k < 6 {
				ids = append(ids, Short(it.ID))
			}
		}
		if len(held) > 6 {
			ids = append(ids, "…")
		}
		when := "the first lease runs until " + leaseEnd(now, soonest)
		if !soonest.After(now) {
			when = "a lease has lapsed: finish or extend before another bot takes it"
			if len(held) > 1 {
				var all []int64
				for _, it := range held {
					all = append(all, it.ID)
				}
				when = "a lease has lapsed: finish, or extend (queue op=extend items=" + idList(all) + "), before another bot takes it"
			}
		}
		lines = append(lines, fmt.Sprintf("  you hold %s (%s): %s · queue op=list mine=true", answer.Count(len(held), "item"), strings.Join(ids, ", "), when))
		calls = append(calls, answer.C("queue", "list", "mine", "true"))
	}
	var ready, paused, stuck, doneMeans []string
	var firstReady, firstStuck string
	for _, q := range all {
		c := counts[q.Name]
		t := folder(q.Name)
		w, err := grants.Decide(ctx, conn, gw, grants.Write, t)
		if err != nil {
			return "", nil, err
		}
		takes := w.Allowed && !w.Override
		if takes && c.Waiting > 0 {
			if !q.PausedAt.IsZero() {
				paused = append(paused, q.Name)
			} else {
				// "vetting 13" read as the total ever added.
				r := fmt.Sprintf("%s %d waiting (oldest %s", q.Name, c.Waiting, strings.TrimSuffix(answer.Ago(now, c.OldestWaiting), " ago"))
				if c.Lapsed > 0 {
					r += fmt.Sprintf("; %d from lapsed leases, free to take", c.Lapsed)
				}
				ready = append(ready, r+")")
				if q.Description != "" && len(doneMeans) < plateQueues {
					doneMeans = append(doneMeans, fmt.Sprintf("    %s, done means: %s", q.Name, plateDescription(q.Name, q.Description, plateDoneMeans)))
				}
				if firstReady == "" {
					firstReady = q.Name
				}
			}
		}
		if c.Stuck > 0 {
			m, err := grants.Decide(ctx, conn, gw, grants.Manage, t)
			if err != nil {
				return "", nil, err
			}
			if m.Allowed || who.Rank == store.RankLibrarian || who.Rank == store.RankHuman {
				stuck = append(stuck, fmt.Sprintf("%s %d", q.Name, c.Stuck))
				if firstStuck == "" {
					firstStuck = q.Name
				}
			}
		}
	}
	if len(ready) > 0 {
		lines = append(lines, "  to take now: "+clipList(ready)+" · queue op=take queue=… request_id=…")
		lines = append(lines, doneMeans...)
		calls = append(calls, answer.C("queue", "take", "queue", firstReady, "n", answer.Placeholder, "request_id", "<new>"))
	}
	if len(paused) > 0 {
		lines = append(lines, "  paused, with work waiting: "+clipList(paused))
	}
	if len(stuck) > 0 {
		// The Chief of Staff and the librarian look after every queue: one
		// call lists the stuck pile of all of them, not one call per queue.
		all := answer.C("queue", "read", "state", "stuck")
		if len(stuck) == 1 && who.Rank != store.RankLibrarian && who.Rank != store.RankChiefOfStaff {
			all = answer.C("queue", "read", "queue", firstStuck, "state", "stuck")
		}
		lines = append(lines, "  stuck in queues you manage: "+clipList(stuck)+" · "+all.String())
		calls = append(calls, all)
	}
	if len(lines) == 0 {
		return "", nil, nil
	}
	return "Your plate (queues):\n" + strings.Join(lines, "\n"), calls, nil
}

func clipList(xs []string) string {
	if len(xs) > plateQueues {
		return strings.Join(xs[:plateQueues], " · ") + fmt.Sprintf(" · and %d more", len(xs)-plateQueues)
	}
	return strings.Join(xs, " · ")
}
