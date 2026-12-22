package queue

import (
	"context"
	"fmt"

	"github.com/rafritts/veratheon-tyrant/internal/grants"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/grantcheck"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/locate"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/roster"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/refs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/work"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// session is what an op on one queue carries: the queue, already checked,
// and who is named how.
type session struct {
	tx     *workspace.Tx
	people *roster.People
	q      store.Queue
}

// open finds a queue for an op that needs level on it. A refusal comes
// back for a name that is no queue, a removed queue, or a missing Grant.
func open(ctx context.Context, tx *workspace.Tx, name string, level grants.Level) (*session, *answer.Refusal, error) {
	people, err := roster.Load(ctx, tx)
	if err != nil {
		return nil, nil, err
	}
	q, ref, err := find(ctx, tx, name)
	if err != nil || ref != nil {
		return nil, ref, err
	}
	if ref, err := grantcheck.Allow(ctx, tx, people, level, folder(q.Name)); err != nil || ref != nil {
		if ref != nil && ref.Why == "" {
			ref.Why = refusalWhy(q.Name, level)
		}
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

// refusalWhy is the sentence of a missing Grant on a queue, in what the
// level lets a bot do there.
func refusalWhy(name string, level grants.Level) string {
	what := map[grants.Level]string{
		grants.Read:   "Adding to or reading queue %s needs %s, and no Grant gives you that. Nothing was changed.",
		grants.Write:  "Taking from queue %s needs %s, and no Grant gives you that. Nothing was taken.",
		grants.Manage: "Changing queue %s, or acting on items another bot holds, needs %s. Nothing was changed.",
	}[level]
	return fmt.Sprintf(what, name, queueGrant(level, name))
}

// queueGrant is the Grant an act on queue name needs, in queue words:
// "write on queues/vetting/ (take, finish, fail)".
func queueGrant(level grants.Level, name string) string {
	return grants.Described(level, grants.On{Kind: "folder", Name: store.FolderQueue + name + "/"})
}

// loadItem finds an item and its queue for an op that needs level on the
// queue.
func loadItem(ctx context.Context, tx *workspace.Tx, id int64, level grants.Level) (*session, store.QueueItem, *answer.Refusal, error) {
	it, err := store.QueueItemByID(ctx, tx.Conn, id)
	if obs.CodeOf(err) == obs.NotFound {
		ref, err := missingItem(ctx, tx, id)
		return nil, store.QueueItem{}, ref, err
	}
	if err != nil {
		return nil, store.QueueItem{}, nil, err
	}
	s, ref, err := open(ctx, tx, it.Queue, level)
	if err == nil && ref != nil && level == grants.Write {
		ref, err = rowIDMixup(ctx, tx, it, ref)
	}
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

// manages says, recording nothing, whether the caller may manage the
// queue: for next: lines.
func (s *session) manages() bool { return s.tx.May(grants.Manage, folder(s.q.Name)) }

// takes says, recording nothing, whether the caller may take from it.
func (s *session) takes() bool { return s.tx.May(grants.Write, folder(s.q.Name)) }

// mayManage checks manage on the queue and records what gave it. The
// librarian and the human manage every queue by rank, which is not an
// override; the Chief of Staff's is recorded as one.
func (s *session) mayManage(ctx context.Context, what string) (string, *answer.Refusal, error) {
	tx, t := s.tx, folder(s.q.Name)
	d, err := tx.Decide(grants.Manage, t)
	if err != nil {
		return "", nil, err
	}
	switch {
	case d.Allowed && !d.Override:
		return "manage on " + s.q.Folder() + ", through " + d.Via, nil, tx.Allow(grants.Manage, t)
	case tx.Caller.Rank == store.RankLibrarian:
		tx.Via("librarian")
		return "the librarian manages every queue", nil, nil
	case tx.Caller.Rank == store.RankHuman:
		tx.Via("human")
		return "the human manages every queue", nil, nil
	case tx.Caller.Rank == store.RankChiefOfStaff:
		return "the Chief of Staff manages every queue, as an override", nil, tx.Allow(grants.Manage, t)
	}
	fix := answer.AskForGrant(d.Missing)
	return "", &answer.Refusal{Code: obs.NoManageGrant,
		Why:     fmt.Sprintf("%s needs %s. Nothing was changed.", what, queueGrant(grants.Manage, s.q.Name)),
		Missing: d.Missing, Have: grantcheck.Have(d), Fix: &fix, Custodian: s.custodian(ctx)}, nil
}

// mayAct checks the caller may finish, extend or fail an item: it holds
// the item (its lease is live, or lapsed with nobody taking the item
// since), or it manages the queue. A bot whose lease lapsed and was taken
// over is told lease_lost.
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
	if d, err := tx.Decide(grants.Manage, folder(s.q.Name)); err != nil {
		return "", nil, err
	} else if d.Allowed {
		standing, ref, err := s.mayManage(ctx, "")
		if err != nil || ref != nil {
			return "", ref, err
		}
		if it.TakenBy != "" {
			standing += ", acting on " + s.people.Who(tx, it.TakenBy) + "'s item"
		}
		return standing, nil, nil
	}
	fix := answer.C("queue", "take", "queue", s.q.Name, "request_id", "<new>")
	why := fmt.Sprintf("You do not hold %s, so you cannot %s it: take it first.", Short(it.ID), verbWord)
	switch {
	case work.HeldByOther(w, tx.Caller.ID, tx.Now):
		why = fmt.Sprintf("%s is held by %s until %s; %s another bot's item needs %s. Nothing was changed.",
			Short(it.ID), s.people.Who(tx, it.TakenBy), leaseEnd(tx.Now, it.LeaseUntil), gerund(verbWord), queueGrant(grants.Manage, s.q.Name))
		fix = answer.C("queue", "read", "id", ID(it.ID))
	case !work.Open(it.State):
		why = fmt.Sprintf("%s is already %s. Nothing was changed.", Short(it.ID), it.State)
		fix = answer.C("queue", "read", "id", ID(it.ID))
	case it.State == work.Stuck:
		why = fmt.Sprintf("%s is stuck and does not come back by itself: only a manager's queue op=requeue id=%s returns it (manage on %s). Nothing was changed.",
			Short(it.ID), ID(it.ID), s.q.Folder())
		fix = answer.C("queue", "read", "id", ID(it.ID))
		return "", &answer.Refusal{Code: obs.Conflict, Why: why, Fix: &fix, Custodian: s.custodian(ctx)}, nil
	}
	return "", &answer.Refusal{Code: obs.NoManageGrant, Why: why, Missing: "holding " + Short(it.ID) + ", or manage on " + s.q.Folder(), Fix: &fix}, nil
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

// custodian is who answers for the queue's folder.
func (s *session) custodian(ctx context.Context) string {
	pl, err := locate.Path(ctx, s.tx, s.people, s.q.Folder())
	if err != nil {
		return ""
	}
	return pl.Custodian
}

// where is the where: line of an answer about the queue.
func (s *session) where(ctx context.Context) (string, error) {
	pl, err := locate.Path(ctx, s.tx, s.people, s.q.Folder())
	if err != nil {
		return "", err
	}
	return "queue " + s.q.Name + " · custodian " + pl.Custodian, nil
}

func itemOf(it store.QueueItem) work.Item {
	return work.Item{State: it.State, Attempts: it.Attempts, TakenBy: it.TakenBy, LeaseUntil: it.LeaseUntil, ReadyAt: it.ReadyAt}
}

func gerund(v string) string {
	switch v {
	case "finish":
		return "finishing"
	case "extend":
		return "extending"
	case "fail":
		return "failing"
	case "release":
		return "releasing"
	}
	return v
}
