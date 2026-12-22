package queue

import (
	"context"
	"fmt"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/grants"
	"github.com/rafritts/veratheon-tyrant/internal/limits"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/roster"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/work"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// ReadStuck answers queue op=read state=stuck without queue=: the stuck pile
// of every queue the caller sees, each item with why it is there, who last
// failed it and when, and its issue. A Chief of Staff told "stuck pile: 4
// items" had to read queue by queue to find them.
func ReadStuck(ctx context.Context, tx *workspace.Tx) (answer.Answer, error) {
	people, err := roster.Load(ctx, tx)
	if err != nil {
		return answer.Answer{}, err
	}
	seen, err := Visible(ctx, tx)
	if err != nil {
		return answer.Answer{}, err
	}
	total, queues := 0, 0
	for _, s := range seen {
		if s.Counts.Stuck > 0 {
			total, queues = total+s.Counts.Stuck, queues+1
		}
	}
	if total == 0 {
		return answer.Answer{Body: fmt.Sprintf("Nothing is stuck in the %s you see.", answer.Count(len(seen), "queue")),
			Next: []answer.Call{answer.C("queue", "list")}}, nil
	}
	issues := tx.May(grants.Read, grants.Folder(store.FolderIssue))
	var b strings.Builder
	fmt.Fprintf(&b, "stuck: %s in %s you see, oldest first in each\n", answer.Count(total, "item"), answer.Count(queues, "queue"))
	shown := 0
	var next []answer.Call
	for _, s := range seen {
		if s.Counts.Stuck == 0 || shown >= limits.ItemsShown {
			continue
		}
		items, err := store.QueueItemsIn(ctx, tx.Conn, store.QueueItemFilter{Queue: s.Queue.Name, States: []string{work.Stuck},
			Limit: limits.ItemsShown - shown, Oldest: true}, tx.Now)
		if err != nil {
			return answer.Answer{}, err
		}
		fmt.Fprintf(&b, "%s (%d):\n", s.Queue.Name, s.Counts.Stuck)
		for _, it := range items {
			l, err := stuckLine(ctx, tx, people, it, issues)
			if err != nil {
				return answer.Answer{}, err
			}
			b.WriteString(l + "\n")
		}
		shown += len(items)
		if len(next) == 0 && len(items) > 0 {
			id := ID(items[0].ID)
			if s.Level == grants.Manage {
				next = append(next, answer.C("queue", "requeue", "id", id, "why", "…"))
				if issues && items[0].IssueID == 0 {
					next = append(next, answer.C("issue", "open", "from", Ref(s.Queue.Name, items[0].ID), "title", "…"))
				}
			}
			next = append(next, answer.C("queue", "read", "id", id))
		}
	}
	if shown < total {
		fmt.Fprintf(&b, "%s more: queue op=read queue=… state=stuck shows one queue's whole pile\n", answer.Count(total-shown, "item"))
	}
	return answer.Answer{Body: strings.TrimRight(b.String(), "\n"), Next: next}, nil
}

// stuckPile is a take's count of the queue's stuck pile, with the call
// that lists it, and for a bot that may manage the queue the call that
// puts one back. "stuck pile: 4 items" alone said nothing of how
// to see them.
func stuckPile(s *session, n int) string {
	if n == 0 {
		return "0 items"
	}
	return answer.Count(n, "item") + ": " + stuckCalls(s)
}

func stuckCalls(s *session) string {
	l := answer.C("queue", "read", "queue", s.q.Name, "state", "stuck").String() + " lists them"
	if s.manages() {
		l += "; " + answer.C("queue", "requeue", "id", "…", "why", "…").String() + " puts one back"
	}
	return l
}

// stuckLine is one stuck item: why, who last failed it and when, and the
// issue concerning it when the caller may read issues.
func stuckLine(ctx context.Context, tx *workspace.Tx, people *roster.People, it store.QueueItem, issues bool) (string, error) {
	l := fmt.Sprintf("  %-6s stuck %s", Short(it.ID), answer.Ago(tx.Now, it.FinishedAt))
	if it.Reason != "" {
		l += ": " + quote(it.Reason, 100)
	}
	evs, err := store.JourneyEvents(ctx, tx.Conn, it.JourneyID)
	if err != nil {
		return "", err
	}
	for k := len(evs) - 1; k >= 0; k-- {
		e := evs[k]
		if e.ItemID != it.ID || e.Principal == "" {
			continue
		}
		switch e.Event {
		case store.ItemFailed:
			l += fmt.Sprintf(" · failed by %s at %s", people.Who(tx, e.Principal), clockOn(tx.Now, e.At))
		case store.ItemGaveUp:
			l += fmt.Sprintf(" · set aside by %s at %s", people.Who(tx, e.Principal), clockOn(tx.Now, e.At))
		case store.ItemLapsed:
			l += fmt.Sprintf(" · %s's lease lapsed at %s", people.Who(tx, e.Principal), clockOn(tx.Now, e.At))
		default:
			continue
		}
		break
	}
	if it.IssueID != 0 && issues {
		l += fmt.Sprintf(" · issue #%d", it.IssueID)
	}
	if it.Title != "" {
		l += " · " + quote(it.Title, 60)
	}
	return l, nil
}
