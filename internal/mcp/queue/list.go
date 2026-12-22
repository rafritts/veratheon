package queue

import (
	"context"
	"fmt"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/grants"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/roster"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/rules"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

var listOp = verb.Op{
	Name:    "list",
	Summary: "The queues you can see, one line each: what waits, what is taken, the stuck pile, and whether you may take. mine=true: the items you hold.",
	Args: []verb.Arg{
		{Name: "mine", Type: verb.Boolean, Summary: "true lists the items you hold, in every queue."},
	},
	Build: func(args verb.Args) (verb.Work, error) {
		mine, err := args.Bool("mine")
		if err != nil {
			return verb.Work{}, err
		}
		return verb.Work{Target: "queues/", Run: func(ctx context.Context, tx *workspace.Tx) (answer.Answer, error) {
			if mine {
				return Mine(ctx, tx)
			}
			return List(ctx, tx)
		}}, nil
	},
}

// Seen is one queue as a list shows it to the caller.
type Seen struct {
	Queue  store.Queue
	Counts store.QueueCounts
	Level  grants.Level // the most the caller holds on it: read, write or manage
	// Override says Level comes from the Chief of Staff's rank, not a
	// Grant: an override, recorded when used.
	Override bool
}

// Visible is every queue the caller may read, with its counts.
func Visible(ctx context.Context, tx *workspace.Tx) ([]Seen, error) {
	all, err := store.Queues(ctx, tx.Conn)
	if err != nil {
		return nil, err
	}
	counts, err := store.AllQueueCounts(ctx, tx.Conn, tx.Now, "")
	if err != nil {
		return nil, err
	}
	if err := store.AddQueueRoutes(ctx, tx.Conn, counts, ""); err != nil {
		return nil, err
	}
	var out []Seen
	for _, q := range all {
		t := folder(q.Name)
		if !tx.May(grants.Read, t) {
			continue
		}
		lvl := grants.Read
		if tx.May(grants.Manage, t) {
			lvl = grants.Manage
		} else if tx.May(grants.Write, t) {
			lvl = grants.Write
		}
		d, err := tx.Decide(lvl, t)
		if err != nil {
			return nil, err
		}
		out = append(out, Seen{Queue: q, Counts: counts[q.Name], Level: lvl, Override: d.Override})
	}
	return out, nil
}

// List answers queue op=list.
func List(ctx context.Context, tx *workspace.Tx) (answer.Answer, error) {
	people, err := roster.Load(ctx, tx)
	if err != nil {
		return answer.Answer{}, err
	}
	seen, err := Visible(ctx, tx)
	if err != nil {
		return answer.Answer{}, err
	}
	if len(seen) == 0 {
		body := "No queue you can see. Queues are made with queue op=create, which needs manage on queues/."
		return answer.Answer{Body: body, Next: []answer.Call{answer.C("enter", "guide", "topic", "work")}}, nil
	}
	var b strings.Builder
	var next []answer.Call
	var stuckIn, idle string
	stuckQueues := 0
	held, err := store.QueueHoldings(ctx, tx.Conn, tx.Now, "")
	if err != nil {
		return answer.Answer{}, err
	}
	gs, err := LoadGrants(ctx, tx)
	if err != nil {
		return answer.Answer{}, err
	}
	head, err := mayTake(ctx, tx, people, gs, seen)
	if err != nil {
		return answer.Answer{}, err
	}
	adders, err := addersRules(ctx, tx)
	if err != nil {
		return answer.Answer{}, err
	}
	fmt.Fprintf(&b, "queues (%d) · %s\n", len(seen), head)
	for _, s := range seen {
		l := listLine(tx, people, s, adders[s.Queue.Name])
		if s.Counts.Waiting+s.Counts.Later+s.Counts.Taken+s.Counts.Stuck == 0 {
			last, err := lastAdded(ctx, tx, people, s.Queue.Name)
			if err != nil {
				return answer.Answer{}, err
			}
			l += " · " + last
		}
		if s.Override {
			as, err := gs.Of(ctx, tx, s.Queue)
			if err != nil {
				return answer.Answer{}, err
			}
			takers, _ := accessLines(people, as)
			l += " · takers by Grant: " + takers
		}
		if h := heldLine(tx, people, held[s.Queue.Name]); h != "" {
			l += " · " + h
		}
		b.WriteString(l + "\n")
		ready := s.Counts.Waiting > 0 && s.Queue.PausedAt.IsZero()
		if ready && s.Level != grants.Read && len(next) == 0 {
			next = append(next, answer.C("queue", "take", "queue", s.Queue.Name, "n", answer.Placeholder, "request_id", "<new>"))
		}
		if s.Counts.Waiting == 0 && s.Queue.PausedAt.IsZero() && s.Queue.EndedAt.IsZero() && s.Level != grants.Read && idle == "" {
			idle = s.Queue.Name
		}
		if s.Counts.Stuck > 0 && s.Level == grants.Manage && stuckIn == "" {
			stuckIn = s.Queue.Name
		}
		if s.Counts.Stuck > 0 {
			stuckQueues++
		}
	}
	// Only while nothing waits for the caller anywhere: with work to
	// take, the take is the next step, not a wait.
	if idle != "" && len(next) == 0 {
		fmt.Fprintf(&b, "wait: %s\n", waitsFor(idle))
	}
	mine, err := store.HeldQueueItems(ctx, tx.Conn, tx.Caller.ID)
	if err != nil {
		return answer.Answer{}, err
	}
	if len(mine) > 0 {
		fmt.Fprintf(&b, "you hold %s: queue op=list mine=true\n", answer.Count(len(mine), "item"))
		next = append([]answer.Call{answer.C("queue", "list", "mine", "true")}, next...)
	}
	if stuckIn != "" {
		next = append(next, answer.C("queue", "read", "queue", stuckIn, "state", "stuck"))
	}
	if stuckQueues > 1 {
		next = append(next, answer.C("queue", "read", "state", "stuck"))
	}
	next = append(next, answer.C("queue", "read", "queue", seen[0].Queue.Name))
	return answer.Answer{Body: strings.TrimRight(b.String(), "\n"), Next: next}, nil
}

// listLine is one queue's line: counts, then what the caller may do.
func listLine(tx *workspace.Tx, people *roster.People, s Seen, adders *rules.Rule) string {
	c, q := s.Counts, s.Queue
	var parts []string
	if !q.PausedAt.IsZero() {
		p := "paused by " + people.Who(tx, q.PausedBy)
		if q.PausedNote != "" {
			p += ": " + quote(q.PausedNote, 60)
		}
		parts = append(parts, p)
	}
	if !q.EndedAt.IsZero() {
		parts = append(parts, "that is all for now ("+saidBy(tx, people, q.EndedBy)+")")
	}
	if c.Waiting > 0 {
		parts = append(parts, fmt.Sprintf("%s, oldest %s", waitingCount(c), strings.TrimSuffix(answer.Ago(tx.Now, c.OldestWaiting), " ago")))
	} else {
		parts = append(parts, "nothing waiting")
	}
	if c.Later > 0 {
		parts = append(parts, fmt.Sprintf("%d later", c.Later))
	}
	if c.Taken > 0 {
		parts = append(parts, fmt.Sprintf("%d taken", c.Taken))
	}
	if c.Stuck > 0 {
		parts = append(parts, fmt.Sprintf("%d stuck", c.Stuck))
	}
	if c.Done > 0 {
		parts = append(parts, doneCount(c))
	}
	may := map[grants.Level]string{grants.Read: "you see it and add", grants.Write: "you take", grants.Manage: "you manage"}[s.Level]
	if s.Level == grants.Read && adders != nil && !names(adders, tx.Caller) {
		may = "you see it; only " + rules.AddersNamed(adders.Params.Who) + " and its takers add"
	}
	if s.Override {
		may += " by your rank, as an override"
	}
	l := fmt.Sprintf("  %-12s %s · %s", q.Name, strings.Join(parts, " · "), may)
	if q.Description != "" {
		l += " · " + shortDescription(q.Name, q.Description, 80)
	}
	return l
}

// Mine answers queue op=list mine=true: the items the caller holds.
func Mine(ctx context.Context, tx *workspace.Tx) (answer.Answer, error) {
	held, err := store.HeldQueueItems(ctx, tx.Conn, tx.Caller.ID)
	if err != nil {
		return answer.Answer{}, err
	}
	added, err := addedLines(ctx, tx)
	if err != nil {
		return answer.Answer{}, err
	}
	if len(held) == 0 {
		body := strings.Join(append([]string{"You hold no items."}, added...), "\n")
		return answer.Answer{Body: body, Next: []answer.Call{answer.C("queue", "list")}}, nil
	}
	var b strings.Builder
	fmt.Fprintf(&b, "you hold %s\n", answer.Count(len(held), "item"))
	for _, it := range held {
		lease := "lease until " + leaseEnd(tx.Now, it.LeaseUntil)
		if !it.LeaseUntil.After(tx.Now) {
			lease = "lease lapsed " + answer.Ago(tx.Now, it.LeaseUntil) + "; another bot may take it"
		}
		l := fmt.Sprintf("  %-6s %s · %s", Short(it.ID), it.Queue, lease)
		if it.Title != "" {
			l += " · " + quote(it.Title, 60)
		}
		b.WriteString(l + "\n")
	}
	for _, l := range added {
		b.WriteString(l + "\n")
	}
	next := []answer.Call{
		finishMany(held),
		answer.C("queue", "extend", "id", ID(held[0].ID), "note", "…"),
	}
	return answer.Answer{Body: strings.TrimRight(b.String(), "\n"), Next: next}, nil
}

// Words is what a listing of areas says the queues area holds: the
// queues the caller can see (every queue, for watch's overview) and their
// work, in place of a count of notes.
func Words(ctx context.Context, tx *workspace.Tx, every bool) (string, error) {
	seen, err := Visible(ctx, tx)
	if every {
		seen, err = everyQueue(ctx, tx)
	}
	if err != nil {
		return "", err
	}
	if len(seen) == 0 {
		if every {
			return "no queues yet · queue op=create", nil
		}
		return "no queue you can see · queue op=list", nil
	}
	var waiting, taken, stuck int
	for _, s := range seen {
		waiting, taken, stuck = waiting+s.Counts.Waiting, taken+s.Counts.Taken, stuck+s.Counts.Stuck
	}
	return fmt.Sprintf("%s: %d waiting, %d taken, %d stuck · queue op=list", answer.Count(len(seen), "queue"), waiting, taken, stuck), nil
}

func everyQueue(ctx context.Context, tx *workspace.Tx) ([]Seen, error) {
	all, err := store.Queues(ctx, tx.Conn)
	if err != nil {
		return nil, err
	}
	counts, err := store.AllQueueCounts(ctx, tx.Conn, tx.Now, "")
	if err != nil {
		return nil, err
	}
	out := make([]Seen, len(all))
	for k, q := range all {
		out[k] = Seen{Queue: q, Counts: counts[q.Name], Level: grants.Manage}
	}
	return out, nil
}

// heldLine names who holds a queue's items under a live lease, with how
// many and the soonest lease end; "" when nobody does. The count is
// written as items: "held by vetter-1 1" read as a typo.
func heldLine(tx *workspace.Tx, people *roster.People, hs []store.QueueHolding) string {
	if len(hs) == 0 {
		return ""
	}
	var parts []string
	for _, h := range hs {
		lease := "lease"
		if h.N > 1 {
			lease = "soonest lease"
		}
		holds := " holds "
		if h.Principal == tx.Caller.ID {
			holds = " hold "
		}
		parts = append(parts, fmt.Sprintf("%s%s%s (%s until %s)", people.Who(tx, h.Principal), holds, answer.Count(h.N, "item"), lease, leaseEnd(tx.Now, h.SoonestEnd)))
	}
	return strings.Join(parts, ", ")
}
