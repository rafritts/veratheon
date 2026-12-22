package queue

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/grants"
	"github.com/rafritts/veratheon-tyrant/internal/limits"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// waitMost is the longest wait= a take accepts.
const waitMost = limits.TakeWaitSeconds * time.Second

// waitArg reads wait=: a span such as 30s, or a number of seconds; 0 when
// not sent. The door does the waiting (verb.Waiter); a take only says, by
// answering Again, that it found nothing yet.
func waitArg(args verb.Args) (time.Duration, error) {
	v, ok := args["wait"]
	if !ok {
		return 0, nil
	}
	d, good := time.Duration(0), false
	switch x := v.(type) {
	case float64:
		d, good = time.Duration(x*float64(time.Second)), x >= 0
	case string:
		s := strings.TrimSpace(x)
		if n, err := strconv.Atoi(s); err == nil {
			d, good = time.Duration(n)*time.Second, n >= 0
		} else if p, err := time.ParseDuration(s); err == nil {
			d, good = p, p >= 0
		}
	}
	if !good || d > waitMost {
		return 0, obs.Ef(obs.BadRequest, nil, "argument wait must be a time such as 30s, at most %ds", limits.TakeWaitSeconds)
	}
	return d, nil
}

// againCall is the same take, waiting: the wait it was sent with, or the
// most when it was sent none.
func againCall(name string, n int, lease time.Duration, w workspace.Wait) answer.Call {
	wait := w.For
	if wait <= 0 {
		wait = waitMost
	}
	args := []string{"queue", name}
	if n > 1 {
		args = append(args, "n", strconv.Itoa(n))
	}
	if lease > 0 {
		args = append(args, "lease", spanArg(lease))
	}
	args = append(args, "wait", seconds(wait), "request_id", "<new>")
	return answer.C("queue", "take", args...)
}

// waitsFor is the pointer to wait= where a taker is shown a queue with
// nothing (else) waiting, in the empty take's words. A bot whose n=3 take
// got one item never saw an empty take, polled queue op=list by hand and
// wrote that there was no wait option.
func waitsFor(name string) string {
	return fmt.Sprintf("with wait=%s a take waits up to %s for an item: queue op=take queue=%s wait=%s", seconds(waitMost), seconds(waitMost), name, seconds(waitMost))
}

// againAt is the soonest moment an item of the queue comes free: a lease
// ending or a later item coming ready. A waiting take is run again just
// after it rather than at its next poll.
func againAt(c store.QueueCounts) *answer.Again {
	var at time.Time
	if c.Taken > 0 {
		at = c.SoonestLeaseEnd
	}
	if c.Later > 0 && !c.NextLater.IsZero() && (at.IsZero() || c.NextLater.Before(at)) {
		at = c.NextLater
	}
	return &answer.Again{At: at}
}

// waitedLine is how a take that waited and found nothing begins.
func waitedLine(name string, w workspace.Wait) string {
	if w.Waited+time.Second < w.For {
		return fmt.Sprintf("take from %s: nothing came in %s of waiting, cut short because this server is restarting.", name, seconds(w.Waited))
	}
	return fmt.Sprintf("take from %s: nothing came in %s of waiting.", name, seconds(w.Waited))
}

// seconds is a wait as wait= takes it, rounded up to the second.
func seconds(d time.Duration) string {
	return fmt.Sprintf("%ds", int((d+time.Second-1)/time.Second))
}

// takeable is a waiting take's check between its runs (verb.Work.Ready),
// on the read path: would Take hand anything out now, and if not, the
// soonest moment it may. It asks the store what Take asks it
// (store.QueueTakeable shares NextQueueItems' conditions), counting a
// lapsed lease that Take would settle first without settling it. A paused
// queue is not takeable: the first run refused it, and the last says so
// if it was paused since. A refusal (the queue or the caller's Grant gone)
// is an error with its code, and the door's ordinary run then gives the
// refusal in full.
func takeable(ctx context.Context, tx *workspace.Tx, name string) (bool, time.Time, error) {
	s, ref, err := open(ctx, tx, name, grants.Write)
	if err != nil {
		return false, time.Time{}, err
	}
	if ref != nil {
		return false, time.Time{}, obs.E(ref.Code, "waiting take check refused", nil)
	}
	if !s.q.PausedAt.IsZero() {
		return false, time.Time{}, nil
	}
	ready, at, err := store.QueueTakeable(ctx, tx.Conn, s.q.Name, tx.Now, s.q.Attempts)
	if err != nil || ready || s.q.EndedAt.IsZero() {
		return ready, at, err
	}
	// That is all for now, said while the take waited: Take answers at once
	// unless an item still waits for a later time.
	c, err := countsOf(ctx, tx, s.q.Name)
	return c.Later == 0, at, err
}
