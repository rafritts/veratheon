package queue

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/grants"
	"github.com/rafritts/veratheon-tyrant/internal/limits"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/roster"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/work"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

var readOp = verb.Op{
	Name:    "read",
	Summary: "One queue's items by state (queue=…, state=stuck), or one item with its payload, result and whole journey across queues (id=…).",
	Args: []verb.Arg{
		{Name: "queue", Type: verb.String, Summary: "The queue's name.", Example: "research"},
		{Name: "id", Type: verb.String, Summary: "One item: 482 or i482."},
		{Name: "state", Type: verb.String, Summary: "open (the default: waiting, later, taken, stuck), waiting, later, taken, stuck, done, dropped or all. state=stuck without queue=: every queue's stuck pile."},
		{Name: "before", Type: verb.String, Summary: "Items older than this one, for the next page."},
		{Name: "whole", Type: verb.Boolean, Summary: "true shows what done means, who takes and adds, and how to pass on whole, even when unchanged since you were shown them."},
	},
	Example: []string{"queue", "research", "state", "stuck"},
	Build: func(args verb.Args) (verb.Work, error) {
		if args.Has("id") {
			id, err := idArg(args)
			if err != nil {
				return verb.Work{}, err
			}
			return verb.Work{Target: "queues/", Run: func(ctx context.Context, tx *workspace.Tx) (answer.Answer, error) {
				return ReadItem(ctx, tx, id)
			}}, nil
		}
		st, err := args.String("state")
		if err != nil {
			return verb.Work{}, err
		}
		if !args.Has("queue") && strings.EqualFold(strings.TrimSpace(st), work.Stuck) {
			return verb.Work{Target: "queues/", Run: func(ctx context.Context, tx *workspace.Tx) (answer.Answer, error) {
				return ReadStuck(ctx, tx)
			}}, nil
		}
		name, err := queueArg(args)
		if err != nil {
			return verb.Work{}, obs.E(obs.BadRequest, "argument queue (a queue's name) or id (an item) is required; state=stuck alone lists every queue's stuck pile", nil)
		}
		states, err := States(st)
		if err != nil {
			return verb.Work{}, err
		}
		var before int64
		if args.Has("before") {
			b, _ := args["before"]
			if before, err = idOf(b); err != nil {
				return verb.Work{}, err
			}
		}
		whole, err := args.Bool("whole")
		if err != nil {
			return verb.Work{}, err
		}
		return verb.Work{Target: store.FolderQueue + name + "/", Run: func(ctx context.Context, tx *workspace.Tx) (answer.Answer, error) {
			return readQueue(ctx, tx, name, states, before, whole)
		}}, nil
	},
}

// States reads state=.
func States(s string) ([]string, error) {
	switch st := strings.ToLower(strings.TrimSpace(s)); st {
	case "", "open":
		return []string{work.Waiting, work.Later, work.Taken, work.Stuck}, nil
	case "all":
		return nil, nil
	case work.Waiting, work.Later, work.Taken, work.Stuck, work.Done, work.Dropped:
		return []string{st}, nil
	}
	return nil, obs.E(obs.BadRequest, "argument state must be open, waiting, later, taken, stuck, done, dropped or all", nil)
}

// Read lists one queue's items in the given states, newest first, a page
// at a time.
func Read(ctx context.Context, tx *workspace.Tx, name string, states []string, before int64) (answer.Answer, error) {
	return readQueue(ctx, tx, name, states, before, false)
}

// readQueue is Read; whole shows what done means whole even to a caller a
// take has shown it to.
func readQueue(ctx context.Context, tx *workspace.Tx, name string, states []string, before int64, whole bool) (answer.Answer, error) {
	s, ref, err := open(ctx, tx, name, grants.Read)
	if err != nil || ref != nil {
		return answer.Answer{Refusal: ref}, err
	}
	q := s.q
	all, err := store.AllQueueCounts(ctx, tx.Conn, tx.Now, q.Name)
	if err != nil {
		return answer.Answer{}, err
	}
	if err := store.AddQueueRoutes(ctx, tx.Conn, all, q.Name); err != nil {
		return answer.Answer{}, err
	}
	c := all[q.Name]
	items, err := store.QueueItemsIn(ctx, tx.Conn, store.QueueItemFilter{Queue: q.Name, States: states, Before: before, Limit: limits.ItemsShown + 1,
		WithLapsed: len(states) == 1 && states[0] == work.Taken}, tx.Now)
	if err != nil {
		return answer.Answer{}, err
	}
	var b strings.Builder
	fmt.Fprintf(&b, "queue %s · %s · %d later · %d taken · %d stuck · %s · %d dropped\n", q.Name, waitingCount(c), c.Later, c.Taken, c.Stuck, doneCount(c), c.Dropped)
	fmt.Fprintf(&b, "lease %s, at most %s per take or extend (%s) · %d attempts before the stuck pile", left(q.Lease()), left(q.LeaseCap()), capName(q), q.Attempts)
	if !q.PausedAt.IsZero() {
		fmt.Fprintf(&b, " · paused by %s %s", s.people.Who(tx, q.PausedBy), answer.Ago(tx.Now, q.PausedAt))
		if q.PausedNote != "" {
			b.WriteString(": " + quote(q.PausedNote, 120))
		}
	}
	b.WriteString("\n")
	if !q.EndedAt.IsZero() {
		fmt.Fprintf(&b, "that is all for now, said by %s %s: a take that finds nothing answers at once · the next item added or passed in takes it back\n",
			s.endedBy(), answer.Ago(tx.Now, q.EndedAt))
	}
	short, err := s.readGuide(ctx, &b, c, whole)
	if err != nil {
		return answer.Answer{}, err
	}
	if c.Waiting+c.Later+c.Taken+c.Stuck == 0 {
		if l, err := lastAdded(ctx, tx, s.people, q.Name); err != nil {
			return answer.Answer{}, err
		} else if l != "" {
			b.WriteString(l + "\n")
		}
	}
	more := len(items) > limits.ItemsShown
	if more {
		items = items[:limits.ItemsShown]
	}
	if len(items) == 0 {
		b.WriteString("no items in these states\n")
	}
	back, err := store.SentBackItems(ctx, tx.Conn, doneIDs(items))
	if err != nil {
		return answer.Answer{}, err
	}
	for _, it := range items {
		b.WriteString(line(tx, s.people, it, q.Attempts, back[it.ID]) + "\n")
	}
	if c.Waiting > 0 && s.takes() && !short {
		b.WriteString(takeShows + "\n")
	}
	if c.Waiting == 0 && q.PausedAt.IsZero() && q.EndedAt.IsZero() && s.takes() {
		b.WriteString("wait: " + waitsFor(q.Name) + "\n")
	}
	var next []answer.Call
	if more {
		next = append(next, answer.C("queue", "read", "queue", q.Name, "before", ID(items[len(items)-1].ID)))
	}
	if len(items) > 0 {
		next = append(next, answer.C("queue", "read", "id", ID(items[0].ID)))
	}
	if c.Waiting > 0 && q.PausedAt.IsZero() && s.takes() {
		next = append(next, answer.C("queue", "take", "queue", q.Name, "request_id", "<new>"))
	}
	// A done count needs a way to see those items.
	if c.Done > 0 && states != nil && !slices.Contains(states, work.Done) {
		next = append(next, answer.C("queue", "read", "queue", q.Name, "state", "done"))
	}
	if c.Stuck > 0 && s.manages() {
		next = append(next, answer.C("queue", "requeue", "id", "…", "why", "…"), answer.C("issue", "open", "from", "#queues/"+q.Name+"/…", "title", "…"))
	}
	return answer.Answer{Body: strings.TrimRight(b.String(), "\n"), Next: next}, nil
}

// ReadItem shows one item: its state, payload, result, and the journey
// it is part of, across queues.
func ReadItem(ctx context.Context, tx *workspace.Tx, id int64) (answer.Answer, error) {
	s, it, ref, err := loadItem(ctx, tx, id, grants.Read)
	if err != nil || ref != nil {
		return answer.Answer{Refusal: ref}, err
	}
	it.State = work.Effective(itemOf(it), tx.Now, s.q.Attempts)
	back, err := store.SentBackItems(ctx, tx.Conn, doneIDs([]store.QueueItem{it}))
	if err != nil {
		return answer.Answer{}, err
	}
	var b strings.Builder
	b.WriteString(strings.TrimLeft(line(tx, s.people, it, s.q.Attempts, back[it.ID]), " ") + "\n")
	fmt.Fprintf(&b, "queue %s · added by %s %s", it.Queue, s.people.Who(tx, it.AddedBy), answer.Ago(tx.Now, it.AddedAt))
	if it.Key != "" {
		b.WriteString(" · key " + it.Key)
	}
	if it.IssueID != 0 {
		fmt.Fprintf(&b, " · issue #%d", it.IssueID)
	}
	b.WriteString("\n")
	if p, _, err := parentLine(ctx, tx, s.people, it, parentResultBytes); err != nil {
		return answer.Answer{}, err
	} else if p != "" {
		b.WriteString(p + "\n")
	}
	if it.Title != "" {
		fmt.Fprintf(&b, "title: %s\n", it.Title)
	}
	if it.Payload != "" {
		fmt.Fprintf(&b, "payload:\n%s\n", indent(it.Payload))
	}
	if it.Progress != "" {
		fmt.Fprintf(&b, "progress (%s):\n%s\n", clockOn(tx.Now, it.ProgressAt), indent(it.Progress))
	}
	if it.Reason != "" {
		fmt.Fprintf(&b, "reason:\n%s\n", indent(it.Reason))
	}
	if it.Result != "" {
		fmt.Fprintf(&b, "result:\n%s\n", indent(it.Result))
	}
	if it.State == work.Waiting && s.takes() {
		b.WriteString(takeShows + "\n")
	}
	evs, err := store.JourneyEvents(ctx, tx.Conn, it.JourneyID)
	if err != nil {
		return answer.Answer{}, err
	}
	lines, hidden := journey(tx, s.people, evs)
	if l := lapseLine(tx, s.people, it); l != "" {
		lines = append(lines, l)
	}
	fmt.Fprintf(&b, "journey (%s):\n", answer.Count(len(lines), "event"))
	for _, h := range hidden {
		fmt.Fprintf(&b, "  %s hidden: they are in queue %s, and no Grant gives you read on queues/%s/\n", answer.Count(h.n, "event"), h.queue, h.queue)
	}
	if len(lines) > journeyShown {
		fmt.Fprintf(&b, "  … %d earlier events\n", len(lines)-journeyShown)
		lines = lines[len(lines)-journeyShown:]
	}
	for _, l := range lines {
		b.WriteString("  " + l + "\n")
	}
	return answer.Answer{Body: strings.TrimRight(b.String(), "\n"), Next: itemNext(s, it)}, nil
}

// lapseLine is the journey's last line for an item whose lease lapsed and
// that no take has settled yet, which has no event of its own: without it
// the journey ends "taken" and a bot reads the item as still held. "" for
// any other item.
func lapseLine(tx *workspace.Tx, people *roster.People, it store.QueueItem) string {
	if it.TakenBy == "" || it.LeaseUntil.After(tx.Now) || (it.State != work.Waiting && it.State != work.Stuck) {
		return ""
	}
	l := fmt.Sprintf("%s %s %s · %s's lease lapsed", clockOn(tx.Now, it.LeaseUntil), Short(it.ID), it.Queue, people.Who(tx, it.TakenBy))
	if it.State == work.Stuck {
		return l + " on its last attempt: stuck"
	}
	return l + ": free to take"
}

// takeShows tells a bot that may take that reading items first is not
// needed: a bot read the items one by one, then took them
// and was shown it all again.
const takeShows = "a take shows each item's payload and earlier results: no need to read them one by one first"

// journeyShown is how many journey events an item's read shows: the
// latest, which say where the work is now.
const journeyShown = 30

// hiddenPart is the events of a journey in a queue the caller may not read.
type hiddenPart struct {
	queue string
	n     int
}

// journey is a journey's events as lines, leaving out those in queues the
// caller may not read, which hidden counts by queue.
func journey(tx *workspace.Tx, people *roster.People, evs []store.QueueEvent) (out []string, hidden []hiddenPart) {
	may := map[string]bool{}
	at := map[string]int{}
	// cameFrom is the queue each item was passed from, so a pass back
	// there reads as sent back.
	cameFrom := map[int64]string{}
	for _, e := range evs {
		if e.Event == store.ItemPassed {
			cameFrom[e.ToItem] = e.Queue
		}
	}
	for _, e := range evs {
		ok, seen := may[e.Queue]
		if !seen {
			ok = tx.May(grants.Read, folder(e.Queue))
			may[e.Queue] = ok
		}
		if !ok {
			if k, there := at[e.Queue]; there {
				hidden[k].n++
			} else {
				at[e.Queue] = len(hidden)
				hidden = append(hidden, hiddenPart{e.Queue, 1})
			}
			continue
		}
		event := e.Event
		switch {
		case e.Event == store.ItemPassed && cameFrom[e.ItemID] == e.Note:
			event = "sent back"
		case e.Event == store.ItemGaveUp:
			event = "set aside as stuck"
		}
		l := fmt.Sprintf("%s %s %s · %s", clockOn(tx.Now, e.At), Short(e.ItemID), e.Queue, event)
		if e.Principal != "" {
			l += " by " + people.Who(tx, e.Principal)
		}
		if e.Holder != "" && e.Holder != e.Principal {
			l += ", held by " + people.Who(tx, e.Holder)
		}
		if e.Attempt > 0 && (e.Event == store.ItemTaken || e.Event == store.ItemFailed || e.Event == store.ItemLapsed) {
			l += fmt.Sprintf(" (attempt %d)", e.Attempt)
		}
		switch {
		case e.Event == store.ItemPassed:
			l += fmt.Sprintf(" → %s in %s", Short(e.ToItem), e.Note)
		case e.Note != "":
			l += ": " + quote(e.Note, 100)
		}
		out = append(out, l)
	}
	return out, hidden
}

func itemNext(s *session, it store.QueueItem) []answer.Call {
	tx := s.tx
	switch {
	case it.State == work.Taken && it.TakenBy == tx.Caller.ID:
		return []answer.Call{answer.C("queue", "finish", "id", ID(it.ID), "result", "…"), answer.C("queue", "extend", "id", ID(it.ID), "note", "…")}
	case it.State == work.Stuck && s.manages():
		return []answer.Call{answer.C("queue", "requeue", "id", ID(it.ID), "why", "…"), answer.C("issue", "open", "from", Ref(it.Queue, it.ID), "title", "…"),
			answer.C("queue", "drop", "id", ID(it.ID), "why", "…")}
	case it.State == work.Waiting && s.takes():
		return []answer.Call{answer.C("queue", "take", "queue", it.Queue, "request_id", "<new>")}
	}
	return []answer.Call{answer.C("queue", "read", "queue", it.Queue)}
}
