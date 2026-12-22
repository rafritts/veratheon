package queue

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/roster"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/work"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// clock is a moment as answers show it: 14:42 UTC, with the date when it
// is not today's.
func clock(t time.Time) string { return t.UTC().Format("15:04 UTC") }

// near is the span within which a moment is told to the second: a bot
// waiting on a lease that ends in 40 seconds must not read "09:42" as
// already past.
const near = 2 * time.Minute

// clockAt is clock to the second when t is within near of now.
func clockAt(now, t time.Time) string {
	if d := t.Sub(now); d > -near && d < near {
		return t.UTC().Format("15:04:05 UTC")
	}
	return clockOn(now, t)
}

func clockOn(now, t time.Time) string {
	if t.UTC().Format("2006-01-02") == now.UTC().Format("2006-01-02") {
		return clock(t)
	}
	return t.UTC().Format("2006-01-02 15:04 UTC")
}

// left is a span ahead in words: "14 minutes", "2 hours", and to the
// second under near.
func left(d time.Duration) string {
	switch {
	case d < time.Second:
		return "under a second"
	case d < near:
		return answer.Count(int(d/time.Second), "second")
	case d < time.Hour:
		return answer.Count(int(d/time.Minute), "minute")
	case d < 48*time.Hour:
		return answer.Count(int(d/time.Hour), "hour")
	}
	return answer.Count(int(d/(24*time.Hour)), "day")
}

// leaseEnd is the end of a lease as every answer tells it: the moment to the
// second and the span to it, "11:13:35 UTC, in 4 min 52 s". A bot told
// "lease ends in 4 minutes" could not tell whether it had time for one more
// step, and one told "11:13 UTC" could not tell how far off that was.
func leaseEnd(now, t time.Time) string {
	at := t.UTC().Format("15:04:05 UTC")
	if t.UTC().Format("2006-01-02") != now.UTC().Format("2006-01-02") {
		at = t.UTC().Format("2006-01-02 15:04:05 UTC")
	}
	d := t.Sub(now)
	if d < 0 {
		return at + ", " + spell(-d) + " ago"
	}
	return at + ", in " + spell(d)
}

// spell is a length of time to the second, in two units at most:
// "52 s", "4 min 52 s", "1 h 5 min", "2 d 3 h".
func spell(d time.Duration) string {
	d = d.Round(time.Second)
	day, h, m, sec := int(d/(24*time.Hour)), int(d/time.Hour)%24, int(d/time.Minute)%60, int(d/time.Second)%60
	two := func(a int, au string, b int, bu string) string {
		if b == 0 {
			return fmt.Sprintf("%d %s", a, au)
		}
		return fmt.Sprintf("%d %s %d %s", a, au, b, bu)
	}
	switch {
	case day > 0:
		return two(day, "d", h, "h")
	case h > 0:
		return two(h, "h", m, "min")
	case m > 0:
		return two(m, "min", sec, "s")
	}
	return fmt.Sprintf("%d s", sec)
}

// waitingCount is "3 waiting", naming those there because a lease
// lapsed: "3 waiting (2 from lapsed leases, free to take)". Without the
// split, a bot read lapsed items as held and left them.
func waitingCount(c store.QueueCounts) string {
	s := fmt.Sprintf("%d waiting", c.Waiting)
	if c.Lapsed > 0 {
		s += fmt.Sprintf(" (%d from lapsed leases, free to take)", c.Lapsed)
	}
	return s
}

// doneCount is how many items are done and where they went: "10 done (5
// passed on to outreach, 1 sent back to vetting)". Without the split, an
// item sent back undone read as one more done, against a queue whose done
// means a draft exists.
func doneCount(c store.QueueCounts) string {
	s := fmt.Sprintf("%d done", c.Done)
	r := c.Routes
	var parts []string
	if r.PassedOn > 0 {
		parts = append(parts, fmt.Sprintf("%d passed on to %s", r.PassedOn, routeTo(r.PassedOnTo)))
	}
	if r.SentBack > 0 {
		parts = append(parts, fmt.Sprintf("%d sent back to %s", r.SentBack, routeTo(r.SentBackTo)))
	}
	if len(parts) > 0 {
		s += " (" + strings.Join(parts, ", ") + ")"
	}
	return s
}

// routeTo names the queues work went to, with how many each when more
// than one: "outreach", or "outreach 3, writing 2".
func routeTo(to map[string]int) string {
	names := make([]string, 0, len(to))
	for q := range to {
		names = append(names, q)
	}
	sort.Strings(names)
	if len(names) == 1 {
		return names[0]
	}
	for k, q := range names {
		names[k] = fmt.Sprintf("%s %d", q, to[q])
	}
	return strings.Join(names, ", ")
}

// quote is text clipped to one line, quoted.
func quote(s string, n int) string {
	s, _, _ = strings.Cut(strings.TrimSpace(s), "\n")
	return strconv.Quote(answer.Clip(s, n))
}

// indent puts every line of a text four spaces in, so an item's payload
// can never pass for a line of the answer around it.
func indent(s string) string {
	return "    " + strings.ReplaceAll(strings.TrimRight(s, "\n"), "\n", "\n    ")
}

// history is what happened to an item before now, in lines a bot that
// picks it up can act on: each earlier attempt, how it ended, and the last
// progress note left. At most the last few attempts are told.
func history(tx *workspace.Tx, people *roster.People, evs []store.QueueEvent, max int) []string {
	type attempt struct {
		by, taken, end, progress string
		progressAt               time.Time
	}
	var all []attempt
	for _, e := range evs {
		switch e.Event {
		case store.ItemTaken:
			all = append(all, attempt{by: people.Who(tx, e.Principal), taken: clockOn(tx.Now, e.At)})
		case store.ItemExtended:
			if len(all) > 0 && e.Note != "" {
				a := &all[len(all)-1]
				a.progress, a.progressAt = e.Note, e.At
			}
		case store.ItemLapsed:
			if len(all) > 0 {
				all[len(all)-1].end = "its lease lapsed at " + clockOn(tx.Now, e.At)
			}
		case store.ItemFailed, store.ItemGaveUp:
			if len(all) > 0 {
				word := "failed it"
				if e.Event == store.ItemGaveUp {
					word = "set it aside as stuck"
				}
				all[len(all)-1].end = fmt.Sprintf("%s at %s: %s", word, clockOn(tx.Now, e.At), quote(e.Note, 120))
			}
		case store.ItemReleased:
			if len(all) > 0 {
				end := "it was released at " + clockOn(tx.Now, e.At)
				if e.Principal != "" && e.Holder != "" && e.Principal != e.Holder {
					end = "it was released by " + people.Who(tx, e.Principal) + " at " + clockOn(tx.Now, e.At)
				}
				if e.Note != "" {
					end += " (" + e.Note + ")"
				}
				all[len(all)-1].end = end
			}
		case store.ItemRequeued:
			all = append(all, attempt{end: quote(e.Note, 120)})
		}
	}
	var out []string
	for _, a := range all {
		if a.by == "" {
			out = append(out, "requeued by a manager, attempts starting again: "+a.end)
			continue
		}
		if a.end == "" {
			continue // the current attempt
		}
		s := fmt.Sprintf("%s took it at %s and %s", a.by, a.taken, a.end)
		if a.progress != "" {
			s += fmt.Sprintf("; last progress (%s): %s", clockOn(tx.Now, a.progressAt), quote(a.progress, 160))
		}
		out = append(out, s)
	}
	if len(out) > max {
		out = append([]string{fmt.Sprintf("… %d earlier attempts: queue op=read id=…", len(out)-max)}, out[len(out)-max:]...)
	}
	return out
}

// parentResultBytes is the most of a parent's result an item shows; the
// rest is named with the call that reads it. 200 characters cut the
// vetting criteria the next bot needed.
const parentResultBytes = 1536

// parentLine says where a passed item came from: the item before it, its
// queue, who finished it and its result, which the next taker needs, up
// to max bytes of it. cut says the result was shortened.
func parentLine(ctx context.Context, tx *workspace.Tx, people *roster.People, it store.QueueItem, max int) (line string, cut bool, err error) {
	if it.ParentID == 0 {
		return "", false, nil
	}
	p, err := store.QueueItemByID(ctx, tx.Conn, it.ParentID)
	if obs.CodeOf(err) == obs.NotFound {
		return fmt.Sprintf("passed from %s, since removed under items_kept", Short(it.ParentID)), false, nil
	}
	if err != nil {
		return "", false, err
	}
	how := "passed"
	if p.ParentID != 0 {
		// Sent back: the parent came from this item's queue.
		if gp, err := store.QueueItemByID(ctx, tx.Conn, p.ParentID); err == nil && gp.Queue == it.Queue {
			how = "sent back"
		}
	}
	s := fmt.Sprintf("%s from %s in queue %s, finished by %s", how, Short(p.ID), p.Queue, people.Who(tx, p.FinishedBy))
	r := strings.TrimSpace(p.Result)
	if r == "" {
		return s, false, nil
	}
	if len(r) > max {
		n := max
		for n > 0 && !utf8.RuneStart(r[n]) {
			n--
		}
		more := len(r) - n
		r = strings.TrimRight(r[:n], " \n") + fmt.Sprintf("…\n(%s more: queue op=read id=%s shows it whole)", answer.Size(more), ID(p.ID))
		cut = true
	}
	return s + "; its result:\n" + indent(r), cut, nil
}

// line is one line of an item in a list: id, state, age and title. back
// says a done item was sent back where it came from, not finished.
func line(tx *workspace.Tx, people *roster.People, it store.QueueItem, threshold int, back bool) string {
	var what string
	switch it.State {
	case "waiting":
		what = "waiting " + answer.Ago(tx.Now, it.ReadyAt)
		if it.TakenBy != "" {
			what = fmt.Sprintf("waiting: %s's lease lapsed at %s, free to take", people.Who(tx, it.TakenBy), clockAt(tx.Now, it.LeaseUntil))
		}
	case "later":
		what = "not before " + clockOn(tx.Now, it.ReadyAt)
	case "taken":
		what = fmt.Sprintf("taken by %s, lease until %s", people.Who(tx, it.TakenBy), leaseEnd(tx.Now, it.LeaseUntil))
	case "stuck":
		what = "stuck " + answer.Ago(tx.Now, it.FinishedAt)
		if it.TakenBy != "" {
			// Lapsed on its last attempt and not yet settled: no finish
			// time, and any reason is an earlier attempt's.
			what = fmt.Sprintf("stuck: %s's lease lapsed at %s on its last attempt", people.Who(tx, it.TakenBy), clockAt(tx.Now, it.LeaseUntil))
		} else if it.Reason != "" {
			what += ": " + quote(it.Reason, 80)
		}
	case "done":
		what = fmt.Sprintf("done %s by %s", answer.Ago(tx.Now, it.FinishedAt), people.Who(tx, it.FinishedBy))
		if back {
			what = "sent back" + strings.TrimPrefix(what, "done")
		}
	case "dropped":
		what = "dropped " + answer.Ago(tx.Now, it.FinishedAt)
	}
	s := fmt.Sprintf("  %-6s %s · attempt %d of %d", Short(it.ID), what, it.Attempts, threshold)
	if it.Title != "" {
		s += " · " + quote(it.Title, 60)
	}
	return s
}

// doneIDs is the ids of the done items, which alone may read as sent back.
func doneIDs(items []store.QueueItem) []int64 {
	var ids []int64
	for _, it := range items {
		if it.State == work.Done {
			ids = append(ids, it.ID)
		}
	}
	return ids
}
