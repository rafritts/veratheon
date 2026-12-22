package queue

import (
	"context"
	"fmt"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/grants"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/work"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// Source is an item an issue is opened from: issue op=open
// from=#queues/vetting/431. The issue says what the item is and why it is
// stuck, so a person can act on it; the item stays where it is, and a
// manager requeues or drops it once the issue is settled.
type Source struct {
	Item         store.QueueItem
	Title, Body  string // what the issue is opened with when the call gives none
	Ref, Changed string
}

// ForIssue finds the item an issue is opened from. Reading its queue is
// enough: anyone who sees an item may raise it.
func ForIssue(ctx context.Context, tx *workspace.Tx, id int64) (Source, *answer.Refusal, error) {
	s, it, ref, err := loadItem(ctx, tx, id, grants.Read)
	if err != nil || ref != nil {
		return Source{}, ref, err
	}
	if it.IssueID != 0 {
		fix := answer.C("issue", "read", "id", fmt.Sprint(it.IssueID))
		return Source{}, &answer.Refusal{Code: obs.Conflict, Fix: &fix,
			Why: fmt.Sprintf("%s already has issue #issues/%d opened from it. Nothing was changed.", Short(id), it.IssueID)}, nil
	}
	state := work.Effective(itemOf(it), tx.Now, s.q.Attempts)
	what := it.Title
	if what == "" {
		what, _, _ = strings.Cut(strings.TrimSpace(it.Payload), "\n")
	}
	src := Source{Item: it, Ref: Ref(it.Queue, it.ID)}
	src.Title = answer.Clip(fmt.Sprintf("%s %s in queue %s: %s", Short(id), state, it.Queue, what), 300)
	var b strings.Builder
	fmt.Fprintf(&b, "Opened from %s, %s in queue %s after %d of %d attempts.\n", src.Ref, state, it.Queue, it.Attempts, s.q.Attempts)
	if it.Reason != "" {
		fmt.Fprintf(&b, "\nWhy: %s\n", it.Reason)
	}
	if it.Payload != "" {
		fmt.Fprintf(&b, "\nPayload:\n\n%s\n", indent(answer.Clip(it.Payload, 2000)))
	}
	fmt.Fprintf(&b, "\nWhen it is settled: queue op=requeue id=%d why=… tries it again, queue op=drop id=%d why=… drops it.", it.ID, it.ID)
	src.Body = b.String()
	return src, nil, nil
}

// Opened marks the item with the issue opened from it, on its journey.
func (src Source) Opened(ctx context.Context, tx *workspace.Tx, issueID int64) error {
	it := src.Item
	it.IssueID = issueID
	if err := store.SaveQueueItem(ctx, tx.Conn, it); err != nil {
		return err
	}
	return store.AddQueueEvent(ctx, tx.Conn, store.QueueEvent{ItemID: it.ID, JourneyID: it.JourneyID, Queue: it.Queue, At: tx.Now,
		Principal: tx.Caller.ID, Event: store.ItemIssue, Note: fmt.Sprintf("#issues/%d", issueID), Attempt: it.Attempts, Why: tx.Why, RequestID: tx.RequestID})
}
