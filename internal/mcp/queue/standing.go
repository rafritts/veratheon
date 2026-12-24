package queue

import (
	"context"
	"fmt"

	"github.com/rafritts/veratheon/internal/mcp/answer"
	"github.com/rafritts/veratheon/internal/mcp/locate"
	"github.com/rafritts/veratheon/internal/mcp/roster"
	"github.com/rafritts/veratheon/internal/obs"
	"github.com/rafritts/veratheon/internal/refs"
	"github.com/rafritts/veratheon/internal/store"
	"github.com/rafritts/veratheon/internal/work"
	"github.com/rafritts/veratheon/internal/workspace"
)

// session is what an op on one queue carries: the queue, already checked,
// and who is named how.
type session struct {
	tx     *workspace.Tx
	people *roster.People
	q      store.Queue
}

// open finds a queue by name. A refusal comes back for a name that is no
// queue or a removed queue.
func open(ctx context.Context, tx *workspace.Tx, name string) (*session, *answer.Refusal, error) {
	people, err := roster.Load(ctx, tx)
	if err != nil {
		return nil, nil, err
	}
	q, ref, err := find(ctx, tx, name)
	if err != nil || ref != nil {
		return nil, ref, err
	}
	return &session{tx: tx, people: people, q: q}, nil, nil
}

// find loads a queue by name, refusing one that does not exist or was
// removed, with the nearest names.
func find(ctx context.Context, tx *workspace.Tx, name string) (store.Queue, *answer.Refusal, error) {
	q, err := store.QueueByName(ctx, tx.Conn, name)
	if obs.CodeOf(err) == obs.NotFound || (err == nil && !q.RemovedAt.IsZero()) {
		all, err := store.Queues(ctx, tx.Conn)
		if err != nil {
			return store.Queue{}, nil, err
		}
		var names []string
		for _, q := range all {
			names = append(names, q.Name)
		}
		fix := answer.C("queue", "list")
		why := fmt.Sprintf("There is no queue %s.", name)
		if len(names) == 0 {
			why += " No queue has been made yet: queue op=create makes one."
		}
		return store.Queue{}, &answer.Refusal{Code: obs.NotFound, Why: why, Fix: &fix, Closest: refs.Nearest(name, names, 3)}, nil
	}
	return q, nil, err
}

// loadItem finds an item and its queue.
func loadItem(ctx context.Context, tx *workspace.Tx, id int64) (*session, store.QueueItem, *answer.Refusal, error) {
	it, err := store.QueueItemByID(ctx, tx.Conn, id)
	if obs.CodeOf(err) == obs.NotFound {
		ref, err := missingItem(ctx, tx, id)
		return nil, store.QueueItem{}, ref, err
	}
	if err != nil {
		return nil, store.QueueItem{}, nil, err
	}
	s, ref, err := open(ctx, tx, it.Queue)
	if err != nil || ref != nil {
		return nil, store.QueueItem{}, ref, err
	}
	return s, it, nil, nil
}

func missingItem(ctx context.Context, tx *workspace.Tx, id int64) (*answer.Refusal, error) {
	last, err := store.LastQueueItemID(ctx, tx.Conn)
	if err != nil {
		return nil, err
	}
	fix := answer.C("queue", "list")
	why := fmt.Sprintf("There is no item %s.", Short(id))
	switch {
	case last == 0:
		why += " No item has been added yet."
	case id <= last:
		why += " It was finished and later removed under the workspace's items_kept setting (library op=workspace)."
	default:
		why += fmt.Sprintf(" The last added is %s.", Short(last))
	}
	return &answer.Refusal{Code: obs.NotFound, Why: why, Fix: &fix}, nil
}

// mayAct checks the caller may finish, extend, fail or release an item:
// it holds the item (its lease is live, or lapsed with nobody taking the
// item since), or the caller is the human overriding a live lease. A
// caller whose lease lapsed and was taken over is told lease_lost.
func (s *session) mayAct(ctx context.Context, it store.QueueItem, verbWord string) (string, *answer.Refusal, error) {
	tx := s.tx
	w := itemOf(it)
	if work.Holding(w, tx.Caller.ID) {
		tx.Via("holder")
		if work.Lapsed(w, tx.Now) || it.State != work.Taken {
			return fmt.Sprintf("your lease lapsed %s and nobody took it since, so it stands", answer.Ago(tx.Now, it.LeaseUntil)), nil, nil
		}
		if verbWord != "extend" {
			return "you held it", nil, nil // its lease ends with this call
		}
		return "you hold it", nil, nil
	}
	held, err := s.heldBefore(ctx, it.ID)
	if err != nil {
		return "", nil, err
	}
	if held && it.TakenBy != "" {
		return "", s.leaseLost(it), nil
	}
	if tx.Caller.Kind == store.KindHuman && work.Open(it.State) && it.State != work.Stuck {
		tx.Via("human")
		standing := "human"
		if it.TakenBy != "" {
			standing += ", acting on " + s.people.Who(tx, it.TakenBy) + "'s item"
		}
		return standing, nil, nil
	}
	fix := answer.C("queue", "take", "queue", s.q.Name, "request_id", "<new>")
	why := fmt.Sprintf("You do not hold %s, so you cannot %s it: take it first. Nothing was changed.", Short(it.ID), verbWord)
	switch {
	case work.HeldByOther(w, tx.Caller.ID, tx.Now):
		why = fmt.Sprintf("%s is held by %s until %s. Nothing was changed.",
			Short(it.ID), s.people.Who(tx, it.TakenBy), leaseEnd(tx.Now, it.LeaseUntil))
		fix = answer.C("queue", "read", "id", ID(it.ID))
	case !work.Open(it.State):
		why = fmt.Sprintf("%s is already %s. Nothing was changed.", Short(it.ID), it.State)
		fix = answer.C("queue", "read", "id", ID(it.ID))
	case it.State == work.Stuck:
		why = fmt.Sprintf("%s is stuck and does not come back by itself: queue op=requeue id=%s why=… returns it. Nothing was changed.",
			Short(it.ID), ID(it.ID))
		fix = answer.C("queue", "requeue", "id", ID(it.ID), "why", "…")
	default:
		ref := &answer.Refusal{Code: obs.Conflict, Why: why, Fix: &fix}
		ref, err = rowIDMixup(ctx, tx, it, ref)
		return "", ref, err
	}
	return "", &answer.Refusal{Code: obs.Conflict, Why: why, Fix: &fix}, nil
}

// heldBefore says whether the caller ever took the item.
func (s *session) heldBefore(ctx context.Context, id int64) (bool, error) {
	return tookOnce(ctx, s.tx, id)
}

func (s *session) leaseLost(it store.QueueItem) *answer.Refusal {
	tx := s.tx
	other := s.people.Who(tx, it.TakenBy)
	why := fmt.Sprintf("Your lease on %s lapsed, and %s took the item %s (attempt %d of %d). Your result was not recorded. Nothing was changed.",
		Short(it.ID), other, answer.Ago(tx.Now, it.TakenAt), it.Attempts, s.q.Attempts)
	have := fmt.Sprintf("nothing on %s; %s holds it until %s", Short(it.ID), other, leaseEnd(tx.Now, it.LeaseUntil))
	if it.State != work.Taken || work.Lapsed(itemOf(it), tx.Now) {
		have = fmt.Sprintf("nothing on %s; %s took it after you", Short(it.ID), other)
	}
	fix := answer.C("comment", "add", "on", "@"+s.people.Name(it.TakenBy), "body", "I had finished "+Short(it.ID)+": …")
	return &answer.Refusal{Code: obs.LeaseLost, Why: why, Have: have, Fix: &fix}
}

// where is the where: line of an answer about the queue.
func (s *session) where(ctx context.Context) (string, error) {
	pl, err := locate.Path(ctx, s.tx, s.q.Folder())
	if err != nil {
		return "", err
	}
	return "queue " + s.q.Name + " · " + pl.String(), nil
}

func itemOf(it store.QueueItem) work.Item {
	return work.Item{State: it.State, Attempts: it.Attempts, TakenBy: it.TakenBy, LeaseUntil: it.LeaseUntil, ReadyAt: it.ReadyAt}
}
