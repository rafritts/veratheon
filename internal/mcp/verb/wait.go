package verb

import (
	"context"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// PollEvery is how often a waiting call asks again when its answer knows
// no sooner moment. Between the first run and the last, asking is the
// work's read check (Work.Ready): one conditional read of the stored file
// (a Get answered "not modified" while the file is unchanged, and a
// download of the file when another machine changed it), no lock and no
// copy. An ordinary run, which is the write path, takes the workspace lock
// and lets it go and copies the whole installed file to a working copy
// before the op runs; it is made only when the check says yes. Several
// machines may serve one workspace, so no in-process wake-up can stand in
// for asking again.
const PollEvery = 2 * time.Second

// wakeAfter is how long after a known moment (a lease ending) the next
// run starts, so that the moment has passed by every clock that judges it.
const wakeAfter = 250 * time.Millisecond

// Waiter runs work that may wait (Work.Wait) for a door: each run is an
// ordinary call to the workspace, holding nothing in between, until a run
// answers anything but Again or the wait is over.
type Waiter struct {
	Now func() time.Time
	// Sleep waits d and reports true, or false when ctx ended first.
	Sleep func(ctx context.Context, d time.Duration) bool
	// Stopping reports that the machine is shutting down: the wait ends
	// with one last ordinary run.
	Stopping func() bool
}

// Sleep is the real Waiter.Sleep.
func Sleep(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return true
	case <-ctx.Done():
		return false
	}
}

// Run answers req through do. Without a wait, or for a dry run, it runs
// once. With one, a first run answering Again is followed by checks
// (check, run with Wait.Check set; nil to run do each time) at the moment
// an answer names when that falls before the next poll, else PollEvery
// later. A check answering without Again (something is ready), refused,
// or from a stale file is followed at once by an ordinary run, which may
// still find nothing if another caller was quicker; then the checks go
// on. When the wait is over, one last ordinary run (More unset, so it is
// logged and says the wait is over) gives the answer. A caller that goes
// away ends the wait at once, unanswered, as a write it left would be.
func (w Waiter) Run(ctx context.Context, wait time.Duration, req workspace.Request, do, check func(context.Context, workspace.Request) answer.Answer) answer.Answer {
	if wait <= 0 || req.DryRun {
		return do(ctx, req)
	}
	start := w.Now()
	end := start.Add(wait)
	run := true // the first run is an ordinary one
	for {
		now := w.Now()
		final := !now.Before(end) || (w.Stopping != nil && w.Stopping())
		req.Wait = workspace.Wait{For: wait, Waited: now.Sub(start), More: !final}
		var a answer.Answer
		if run || final || check == nil {
			a = do(ctx, req)
			if a.Again == nil || a.Refused() || final {
				return a
			}
		} else {
			c := req
			c.Wait.Check = true
			a = check(ctx, c)
			// A stale file is the last copy seen while the store cannot be
			// reached; the ordinary run says so as the write path does.
			if a.Again == nil || a.Refused() || a.Stale {
				run = true
				continue
			}
		}
		run = false
		next := now.Add(PollEvery)
		if at := a.Again.At.Add(wakeAfter); a.Again.At.After(now) && at.Before(next) {
			next = at
		}
		if next.After(end) {
			next = end
		}
		if !w.Sleep(ctx, next.Sub(now)) {
			return answer.Answer{Refusal: answer.Refuse(obs.E(obs.Timeout, "caller left while the call waited", ctx.Err()))}
		}
	}
}
