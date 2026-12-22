package queue

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/store"
)

// A take repeats text that is the same from one take to the next by the
// same bot on the same queue: what done means, that a finish is final and
// how to tie an issue to an item, how to pass an item on, and what the
// lease is. Bots taking a few items at a time were shown it on every take
// and stopped reading it, and it cost their owner tokens. So a take shows
// it whole the first time in the bot's session and whenever any of it
// changed, else one line naming the call that shows it whole; the items,
// the lease end, the routes this take's items may go, refusals and the
// stuck pile are always said. A session starts at enter op=briefing (see
// workspace/seen.go for where "seen" is kept, and why).

// takeKey names a queue's take guide in a caller's session memory.
func takeKey(queue string) string { return "take:" + strings.ToLower(queue) }

// readKey names what a queue read shows that rarely changes.
func readKey(queue string) string { return "read:" + strings.ToLower(queue) }

// digest is a short digest of texts, to tell whether what was shown has
// changed.
func digest(parts ...string) string {
	h := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return hex.EncodeToString(h[:8])
}

// wholeCall is the call that shows a queue's unchanging text whole.
func wholeCall(queue string) string { return "queue op=read queue=" + queue + " whole=true" }

// finalLine is said once with what done means: takers did not know a
// finish could not be taken back, nor how to tie an issue to an item they
// could not finish.
func finalLine(queue string) string {
	return fmt.Sprintf("A finish is final for you; dry_run=true previews one. Could not finish one? issue op=open from=#queues/%s/<id> ties an issue to it.", queue)
}

// takeSeen is when a take last showed the caller this queue's guide whole
// in the caller's session; zero if not. A briefing on this machine since
// then makes it zero; with no memory of a briefing (a restart, another
// machine) the file decides.
func (s *session) takeSeen(ctx context.Context) (time.Time, error) {
	seen, err := store.QueueSeen(ctx, s.tx.Conn, s.q.Name, s.tx.Caller.ID)
	if err != nil {
		return time.Time{}, err
	}
	if _, shown, begun := s.tx.ShownInSession(takeKey(s.q.Name)); begun && !shown {
		return time.Time{}, nil
	}
	return seen.At, nil
}

// guide is how a take shows the text that rarely changes.
type guide struct {
	whole bool
	seen  time.Time // when last shown whole, if ever
}

// takeGuide decides whether this take shows the guide whole, and when it
// does, records that beside the take's own change (and in the session
// memory once the take succeeds; never for a dry run).
func (s *session) takeGuide(ctx context.Context, pass, lease string) (guide, error) {
	tx, q := s.tx, s.q
	h := digest(q.Description, finalLine(q.Name), pass, lease)
	seen, err := store.QueueSeen(ctx, tx.Conn, q.Name, tx.Caller.ID)
	if err != nil {
		return guide{}, err
	}
	_, shown, begun := tx.ShownInSession(takeKey(q.Name))
	fresh := begun && !shown
	if !seen.At.IsZero() && !fresh && seen.Hash == h && !q.DescribedAt.After(seen.At) {
		return guide{seen: seen.At}, nil
	}
	if err := store.SetQueueSeen(ctx, tx.Conn, q.Name, tx.Caller.ID, store.Seen{At: tx.Now, Hash: h}); err != nil {
		return guide{}, err
	}
	tx.MarkShown(takeKey(q.Name), h)
	return guide{whole: true, seen: seen.At}, nil
}

// head is the guide's part of a take's body: what done means whole, or the
// one line.
func (g guide) head(s *session, routes routes) string {
	q := s.q
	if g.whole {
		if q.Description == "" {
			return ""
		}
		d := takeDescription(q.Name, q.Description) + "    " + finalLine(q.Name) + "\n"
		if !g.seen.IsZero() && q.DescribedAt.After(g.seen) {
			d = strings.Replace(d, "done means (queue "+q.Name+"):", "done means (queue "+q.Name+", changed since your take at "+clockOn(s.tx.Now, g.seen)+"):", 1)
		}
		return d
	}
	var what []string
	if q.Description != "" {
		what = append(what, "done means")
	}
	if len(routes.on) > 0 || len(routes.back) > 0 {
		what = append(what, "how to pass on")
	}
	what = append(what, "the lease")
	list := strings.Join(what, ", ")
	if n := len(what); n > 1 {
		list = strings.Join(what[:n-1], ", ") + " and " + what[n-1]
	}
	return fmt.Sprintf("%s: unchanged since your take at %s · %s shows them\n", list, clockOn(s.tx.Now, g.seen), wholeCall(q.Name))
}
