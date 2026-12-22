package queue

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/rules"
	"github.com/rafritts/veratheon-tyrant/internal/store"
)

// nothingWaits answers a take that found nothing ready, saying when the
// soonest item may be: a lease ending or a later item coming ready, to
// the second when it is close: a bot read "09:42 UTC" as passed, eleven
// seconds before the lease ended. again is the same take
// with wait=, offered first: a take sent without it says what it does.
func (s *session) nothingWaits(ctx context.Context, c store.QueueCounts, again answer.Call) (answer.Answer, error) {
	w := s.tx.Wait
	body := fmt.Sprintf("take from %s: nothing is waiting.", s.q.Name)
	if w.For > 0 {
		body = waitedLine(s.q.Name, w)
	}
	more, err := s.elsewhere(ctx, c, true)
	if err != nil {
		return answer.Answer{}, err
	}
	body += " Nothing was taken, and nothing was written." + more
	supply, err := s.supply(ctx)
	if err != nil {
		return answer.Answer{}, err
	}
	// Said here, so a taker knows waiting is not mistaken: a feeder that
	// has finished says so with queue op=end.
	if s.q.EndedAt.IsZero() {
		body += "\n" + supply + " · nobody has said that is all for now (queue op=end), so waiting is reasonable"
	} else {
		body += fmt.Sprintf("\n%s · %s said that is all for now %s; the later items are what is left", supply, s.endedBy(), answer.Ago(s.tx.Now, s.q.EndedAt))
	}
	if w.For == 0 {
		body += fmt.Sprintf("\nwait: with wait=%s a take waits up to %s for an item, and takes a lapsed lease as it ends.", seconds(waitMost), seconds(waitMost))
	}
	next := []answer.Call{again, answer.C("queue", "list")}
	if c.Stuck > 0 && s.manages() {
		next = append(next, answer.C("queue", "read", "queue", s.q.Name, "state", "stuck"))
	}
	return answer.Answer{Body: body, Next: next, Again: againAt(c)}, nil
}

// allForNow answers a take that found nothing ready in a queue whose
// adder said that is all for now: at once, without Again, so a waiting
// take ends rather than waits for work nobody means to add.
func (s *session) allForNow(ctx context.Context, c store.QueueCounts) (answer.Answer, error) {
	tx, q := s.tx, s.q
	body := fmt.Sprintf("take from %s: nothing is waiting, and %s said that is all for now %s.", q.Name, s.endedBy(), answer.Ago(tx.Now, q.EndedAt))
	// The first run of a waiting take has waited a moment, not a second.
	if tx.Wait.Waited >= time.Second {
		body = fmt.Sprintf("take from %s: nothing came in %s of waiting, and %s said that is all for now %s.", q.Name, seconds(tx.Wait.Waited), s.endedBy(), answer.Ago(tx.Now, q.EndedAt))
	}
	more, err := s.elsewhere(ctx, c, false)
	if err != nil {
		return answer.Answer{}, err
	}
	body += " Nothing was taken, and nothing was written." + more
	supply, err := s.supply(ctx)
	if err != nil {
		return answer.Answer{}, err
	}
	body += "\n" + supply
	body += "\ndone for now: there is no need to wait or to report a stalled feeder. Anything added later takes back that is all for now, and a later take finds it."
	next := []answer.Call{answer.C("queue", "list")}
	if c.Stuck > 0 && s.manages() {
		next = append(next, answer.C("queue", "read", "queue", q.Name, "state", "stuck"))
	}
	return answer.Answer{Body: body, Next: next}, nil
}

// elsewhere is what of the queue is in other states than ready, as an
// empty take says it: items others hold, later ones, the stuck pile.
// Who holds the taken items and the wait= that reaches the soonest lapse
// are said, the wait only when waitHint: a vetter had no way to wait for a
// teammate's lease to lapse.
func (s *session) elsewhere(ctx context.Context, c store.QueueCounts, waitHint bool) (string, error) {
	now := s.tx.Now
	var parts []string
	if c.Taken > 0 {
		hs, err := store.QueueHoldings(ctx, s.tx.Conn, now, s.q.Name)
		if err != nil {
			return "", err
		}
		var holders []string
		taken := fmt.Sprintf("%d taken by others", c.Taken)
		for _, h := range hs[s.q.Name] {
			holds := " holds "
			if h.Principal == s.tx.Caller.ID {
				holds, taken = " hold ", fmt.Sprintf("%d taken", c.Taken)
			}
			holders = append(holders, s.people.Who(s.tx, h.Principal)+holds+answer.Count(h.N, "item"))
		}
		if len(holders) > 0 {
			taken += " (" + strings.Join(holders, ", ") + ")"
		}
		taken += fmt.Sprintf("; the soonest lease runs until %s, when that item waits again unless finished", leaseEnd(now, c.SoonestLeaseEnd))
		if waitHint {
			taken += "; " + lapseWait(now, c.SoonestLeaseEnd)
		}
		parts = append(parts, taken)
	}
	if c.Later > 0 {
		parts = append(parts, fmt.Sprintf("%d waiting for a later time, the first ready in %s, at %s", c.Later, left(c.NextLater.Sub(now)), clockAt(now, c.NextLater)))
	}
	if c.Stuck > 0 {
		parts = append(parts, fmt.Sprintf("%d on the stuck pile (%s)", c.Stuck, stuckCalls(s)))
	}
	if len(parts) == 0 {
		return "", nil
	}
	return " " + strings.Join(parts, " · ") + ".", nil
}

// lapseWait is the wait= that takes the item whose lease ends at end as
// it lapses, or, past the longest wait, from when to send it. The lapse
// comes first and the send time reads "from … on": "wait=50s sent at
// 07:13:39 UTC" was read as the time of the bot's own call, and the bot
// thought the clock had stopped.
func lapseWait(now, end time.Time) string {
	d := end.Sub(now) + time.Second
	if d <= waitMost {
		return fmt.Sprintf("a take with wait=%s takes it as it lapses", seconds(d))
	}
	return fmt.Sprintf("it lapses at %s, past the longest wait (%s); a take with wait=%s sent from %s on catches it", end.UTC().Format("15:04:05 UTC"), seconds(waitMost), seconds(waitMost), end.Add(-waitMost+time.Second).UTC().Format("15:04:05 UTC"))
}

// supply is what the store knows of the work coming to the queue: who last
// added and when, how much in all, and who may add when a Rule limits it.
// Without it, a vetter finding nothing could not tell a feeder that had
// finished from one that had died, polled for ten minutes and opened a
// spurious issue.
func (s *session) supply(ctx context.Context) (string, error) {
	tx := s.tx
	l, err := store.LastAdded(ctx, tx.Conn, s.q.Name)
	if err != nil {
		return "", err
	}
	var line string
	switch {
	case l.Total == 0 && l.At.IsZero():
		line = "supply: nothing has ever been added"
	case l.At.IsZero():
		line = fmt.Sprintf("supply: %d added in all, none still kept", l.Total)
	default:
		who := s.people.Who(tx, l.By)
		if who != "you" {
			who = "@" + who
		}
		line = fmt.Sprintf("supply: last added by %s %s, %d in all", who, answer.Ago(tx.Now, l.At), l.Total)
	}
	r, err := AddersRule(ctx, tx, s.q.Name)
	if err != nil {
		return "", err
	}
	if r != nil {
		line += fmt.Sprintf(" · only %s add (Rule %d), with the takers and managers", rules.AddersNamed(r.Params.Who), r.ID)
	}
	return line, nil
}
