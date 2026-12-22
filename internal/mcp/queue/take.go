package queue

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/grants"
	"github.com/rafritts/veratheon-tyrant/internal/limits"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/work"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

var takeOp = verb.Op{
	Name:          "take",
	NotForSupport: true,
	Summary:       "Take up to n waiting items, oldest first, each yours under a lease. Needs write on the queue. Always send request_id: a retry returns the same items.",
	Args: []verb.Arg{
		{Name: "queue", Type: verb.String, Required: true, Summary: "The queue's name.", Example: "research"},
		{Name: "n", Type: verb.Integer, Summary: "How many, 1 to 20; default 1. Fewer come when fewer wait."},
		{Name: "lease", Type: verb.String, Summary: "How long they are yours, such as 45m; default the queue's lease, which is also the most you may ask for unless the queue sets lease_max."},
		{Name: "wait", Type: verb.String, Summary: "When nothing waits, wait for an item up to this long, such as 50s (the most), instead of answering at once; a lapsed lease is taken as it ends."},
	},
	Mutates: true,
	Example: []string{"queue", "research", "n", "3", "request_id", "take-research-1"},
	Build: func(args verb.Args) (verb.Work, error) {
		name, err := queueArg(args)
		if err != nil {
			return verb.Work{}, err
		}
		n, err := args.Int("n", 1)
		if err != nil {
			return verb.Work{}, err
		}
		if n < 1 || n > limits.ItemsPerTake {
			return verb.Work{}, obs.Ef(obs.BadRequest, nil, "argument n must be from 1 to %d", limits.ItemsPerTake)
		}
		lease, err := leaseArg(args, "lease")
		if err != nil {
			return verb.Work{}, err
		}
		wait, err := waitArg(args)
		if err != nil {
			return verb.Work{}, err
		}
		return verb.Work{Target: store.FolderQueue + name + "/", Wait: wait, Run: func(ctx context.Context, tx *workspace.Tx) (answer.Answer, error) {
			return Take(ctx, tx, name, n, lease)
		}, Ready: func(ctx context.Context, tx *workspace.Tx) (bool, time.Time, error) {
			return takeable(ctx, tx, name)
		}}, nil
	},
}

// Take hands the caller up to n ready items of a queue under a lease
// (0 is the queue's own). A take that finds nothing changes nothing and
// uploads nothing; so does a take from a paused queue, which is refused.
// A take that found nothing answers Again, for a door running it with
// wait= (tx.Wait) to run it again.
func Take(ctx context.Context, tx *workspace.Tx, name string, n int, lease time.Duration) (answer.Answer, error) {
	s, ref, err := open(ctx, tx, name, grants.Write)
	if err != nil || ref != nil {
		return answer.Answer{Refusal: ref}, err
	}
	q := s.q
	if !q.PausedAt.IsZero() {
		return s.paused(ctx)
	}
	asked := lease
	if r := overCap(q, asked, "take", answer.C("queue", "take", "queue", q.Name, "n", fmt.Sprint(n), "lease", spanArg(q.LeaseCap()), "request_id", "<new>")); r != nil {
		return answer.Answer{Refusal: r}, nil
	}
	if lease == 0 {
		lease = q.Lease()
	}
	settled, err := settle(ctx, tx, q)
	if err != nil {
		return answer.Answer{}, err
	}
	ready, err := store.NextQueueItems(ctx, tx.Conn, q.Name, tx.Now, q.Attempts, n)
	if err != nil {
		return answer.Answer{}, err
	}
	if len(ready) == 0 {
		tx.Unchanged()
		c, err := countsOf(ctx, tx, q.Name)
		if err != nil {
			return answer.Answer{}, err
		}
		if !q.EndedAt.IsZero() && c.Later == 0 {
			return s.allForNow(ctx, c)
		}
		return s.nothingWaits(ctx, c, againCall(q.Name, n, asked, tx.Wait))
	}

	until := tx.Now.Add(lease)
	var b strings.Builder
	var taken []store.QueueItem
	budget := limits.TakeAnswerBytes
	cut := 0
	for _, it := range ready {
		if len(taken) > 0 && len(it.Payload) > budget {
			cut++
			continue
		}
		budget -= len(it.Payload)
		it.State, it.Attempts, it.TakenBy, it.TakenAt, it.LeaseUntil, it.ChangedAt = work.Taken, it.Attempts+1, tx.Caller.ID, tx.Now, until, tx.Now
		it.Progress, it.ProgressAt = "", time.Time{}
		if err := store.SaveQueueItem(ctx, tx.Conn, it); err != nil {
			return answer.Answer{}, err
		}
		if err := store.AddQueueEvent(ctx, tx.Conn, store.QueueEvent{ItemID: it.ID, JourneyID: it.JourneyID, Queue: q.Name, At: tx.Now,
			Principal: tx.Caller.ID, Event: store.ItemTaken, Attempt: it.Attempts, Why: tx.Why, RequestID: tx.RequestID}); err != nil {
			return answer.Answer{}, err
		}
		taken = append(taken, it)
	}
	c, err := countsOf(ctx, tx, q.Name)
	if err != nil {
		return answer.Answer{}, err
	}

	waited := ""
	if tx.Wait.Waited > 0 {
		waited = " after waiting " + seconds(tx.Wait.Waited)
	}
	head := fmt.Sprintf("take from %s%s: %s yours until %s · %s", q.Name, waited, itemsAre(len(taken)), leaseEnd(tx.Now, until), waitingPhrase(c, tx.Now))
	if len(taken) < n && c.Waiting <= 0 {
		head += "; " + waitsFor(q.Name)
	}
	fmt.Fprintln(&b, head)
	rt, err := passRoutes(ctx, tx, taken, q.Name)
	if err != nil {
		return answer.Answer{}, err
	}
	pass, leaseText := rt.whole(passHow(len(taken))), leaseCheck(q, asked)
	g, err := s.takeGuide(ctx, pass, leaseText)
	if err != nil {
		return answer.Answer{}, err
	}
	b.WriteString(g.head(s, rt))
	// The parents' results share a budget, so many items still fit.
	parentMax := min(parentResultBytes, max(300, takeParentBytes/len(taken)))
	var shortened []string
	for _, it := range taken {
		block, cut, err := s.itemBlock(ctx, it, parentMax)
		if err != nil {
			return answer.Answer{}, err
		}
		if cut {
			shortened = append(shortened, Short(it.ID))
		}
		b.WriteString("\n" + block)
	}
	if len(shortened) > 0 {
		fmt.Fprintf(&b, "\nthe result passed with %s is shortened to %s here; each names the queue op=read that shows it whole.\n",
			strings.Join(shortened, ", "), answer.Size(parentMax))
	}
	if !g.whole {
		pass = rt.short()
	}
	if pass != "" {
		fmt.Fprintf(&b, "\n%s\n", pass)
	}
	if cut > 0 {
		fmt.Fprintf(&b, "\n%s left waiting: their payloads would pass %s in one answer (take_answer_bytes).\n", answer.Count(cut, "more item"), answer.Size(limits.TakeAnswerBytes))
	}

	w, err := s.where(ctx)
	if err != nil {
		return answer.Answer{}, err
	}
	var ids []string
	for _, it := range taken {
		ids = append(ids, Short(it.ID))
	}
	changed := fmt.Sprintf("%s waiting → taken by you", answer.Count(len(taken), "item"))
	if settled > 0 {
		changed += fmt.Sprintf(" · lapsed leases settled first: %s", answer.Count(settled, "item"))
	}
	var checks answer.Checks
	switch {
	case tx.RequestID == "":
		checks.Add("request_id", "none sent; a retry after a lost reply would take more items, so send request_id= next time")
	case g.whole:
		checks.Add("request_id", "sent; a retry returns these same items")
	default:
		checks.Add("request_id", "sent")
	}
	if g.whole {
		checks.Add("paused", "no")
		checks.Add("lease", leaseText)
	} else {
		checks.Add("lease", shortLease(leaseText))
	}
	checks.Add("stuck pile", stuckPile(s, c.Stuck))
	first := ID(taken[0].ID)
	undo := answer.C("queue", "release", "id", first)
	if len(taken) > 1 {
		undo = releaseMany(taken)
	}
	st := &answer.Status{Did: fmt.Sprintf("queue take %s  %s  (yours until %s)", q.Name, strings.Join(ids, ", "), leaseEnd(tx.Now, until)),
		Where: w, Changed: changed, Checked: checks, Undo: &undo}
	next := []answer.Call{answer.C("queue", "finish", "id", first, "result", "…", "request_id", "<new>")}
	if len(taken) > 1 {
		next = []answer.Call{finishMany(taken)}
	}
	extend := answer.C("queue", "extend", "id", first, "note", "…")
	if len(taken) > 1 {
		extend = extendMany(taken)
	}
	next = append(next, extend, answer.C("queue", "fail", "id", first, "reason", "…"))
	return answer.Answer{Body: strings.TrimRight(b.String(), "\n"), Status: st, Next: next}, nil
}

// takeParentBytes is how much of the parents' results one take shows,
// shared among its items.
const takeParentBytes = 16 << 10

// itemBlock is one taken item as the taker needs it: what attempt this
// is, who added it, what happened before, where it came from, and the
// payload as added.
func (s *session) itemBlock(ctx context.Context, it store.QueueItem, parentMax int) (string, bool, error) {
	tx := s.tx
	var b strings.Builder
	head := fmt.Sprintf("%s · attempt %d of %d · added by %s %s", Short(it.ID), it.Attempts, s.q.Attempts, s.people.Who(tx, it.AddedBy), answer.Ago(tx.Now, it.AddedAt))
	if it.Key != "" {
		head += " · key " + it.Key
	}
	fmt.Fprintln(&b, head)
	// Always read: a requeued item is on attempt 1 again, and its taker
	// still needs to know why it was stuck.
	evs, err := store.ItemEvents(ctx, tx.Conn, it.ID)
	if err != nil {
		return "", false, err
	}
	for _, h := range history(tx, s.people, evs, 2) {
		fmt.Fprintf(&b, "  before you: %s\n", h)
	}
	p, cut, err := parentLine(ctx, tx, s.people, it, parentMax)
	if err != nil {
		return "", false, err
	}
	if p != "" {
		fmt.Fprintf(&b, "  %s\n", p)
	}
	if it.Title != "" {
		fmt.Fprintf(&b, "  title: %s\n", it.Title)
	}
	// Said before the work, not only by a fail afterwards: two vetters
	// spent an issue op=list to learn the fault was already reported.
	known, err := reported(ctx, tx, it)
	if err != nil {
		return "", false, err
	}
	if l := takeReportedLine(tx, known); l != "" {
		fmt.Fprintf(&b, "  %s\n", l)
	}
	if it.Payload != "" {
		fmt.Fprintf(&b, "  payload:\n%s\n", indent(it.Payload))
	}
	return b.String(), cut, nil
}

// paused refuses a take from a paused queue, quietly: a bot polling it
// must not upload the file at every poll.
func (s *session) paused(ctx context.Context) (answer.Answer, error) {
	tx, q := s.tx, s.q
	tx.QuietRefusal()
	why := fmt.Sprintf("Queue %s was paused by %s %s", q.Name, s.people.Who(tx, q.PausedBy), answer.Ago(tx.Now, q.PausedAt))
	if q.PausedNote != "" {
		why += ": " + quote(q.PausedNote, 200)
	}
	why += ". Nothing was taken. Adding still works, and items you hold can still be finished."
	held, err := store.HeldQueueItems(ctx, tx.Conn, tx.Caller.ID)
	if err != nil {
		return answer.Answer{}, err
	}
	var mine []string
	for _, it := range held {
		if strings.EqualFold(it.Queue, q.Name) {
			mine = append(mine, fmt.Sprintf("%s (lease until %s)", Short(it.ID), leaseEnd(tx.Now, it.LeaseUntil)))
		}
	}
	have := "no items in this queue"
	if len(mine) > 0 {
		have = "you hold " + strings.Join(mine, ", ")
	}
	fix := answer.C("queue", "list")
	ask := fmt.Sprintf("%s resumes it with queue op=change queue=%s paused=false", s.custodian(ctx), q.Name)
	return answer.Answer{Refusal: &answer.Refusal{Code: obs.QueuePaused, Why: why, Have: have, Fix: &fix, Ask: ask}}, nil
}

func itemsAre(n int) string {
	if n == 1 {
		return "1 item is"
	}
	return fmt.Sprintf("%d items are", n)
}

// waitingPhrase is how much still waits and for how long.
func waitingPhrase(c store.QueueCounts, now time.Time) string {
	if c.Waiting <= 0 {
		return "nothing else waiting"
	}
	// "7 still waiting" read as 7 more for this bot, and
	// other takers emptied the queue first.
	return fmt.Sprintf("%d left for any taker, oldest %s", c.Waiting, strings.TrimSuffix(answer.Ago(now, c.OldestWaiting), " ago"))
}

// countsOf is one queue's counts at the transaction's moment.
func countsOf(ctx context.Context, tx *workspace.Tx, name string) (store.QueueCounts, error) {
	all, err := store.AllQueueCounts(ctx, tx.Conn, tx.Now, name)
	return all[name], err
}
