package queue_test

import (
	"context"
	"database/sql"
	"strings"
	"testing"
	"time"

	"github.com/rafritts/veratheon/internal/mcp/answer"
	"github.com/rafritts/veratheon/internal/mcp/queue"
	"github.com/rafritts/veratheon/internal/mcp/verb"
	"github.com/rafritts/veratheon/internal/mcp/verb/verbtest"
	"github.com/rafritts/veratheon/internal/obs"
)

// twoHeld is tyrant holding i1 from research and i2 from writing.
func twoHeld(t *testing.T) *scene {
	s := newScene(t)
	s.line()
	s.must(s.human, "add", verb.Args{"queue": "research", "payload": "Hooli"})
	s.must(s.human, "add", verb.Args{"queue": "writing", "payload": "Initech"})
	s.must(s.tyrant, "take", verb.Args{"queue": "research", "request_id": "a"})
	s.must(s.tyrant, "take", verb.Args{"queue": "writing", "request_id": "b"})
	return s
}

// finish, fail, extend and release take queue= as a check: the right queue
// changes nothing about the call, a wrong one is refused before anything is
// written, naming where the item is.
func TestQueueIsACheckOnFinishFailExtendAndRelease(t *testing.T) {
	ops := []struct {
		op    string
		args  verb.Args
		after string // item 1's state once the call goes through
	}{
		{"finish", verb.Args{"id": 1, "result": "done"}, "done"},
		{"fail", verb.Args{"id": 1, "reason": "no site"}, "waiting"},
		{"extend", verb.Args{"id": 1, "note": "half"}, "taken"},
		{"release", verb.Args{"id": 1}, "waiting"},
	}
	for _, c := range ops {
		t.Run(c.op+" wrong queue", func(t *testing.T) {
			s := twoHeld(t)
			args := verb.Args{"queue": "writing"}
			for k, v := range c.args {
				args[k] = v
			}
			a := s.do(s.tyrant, c.op, args)
			verbtest.Want(t, a, obs.Conflict)
			has(t, a.Render(), "i1 is in queue research, not writing", "Nothing was changed")
			if got := s.state(1); got != "taken" {
				t.Errorf("a refused %s changed i1 to %s", c.op, got)
			}
		})
		t.Run(c.op+" right queue", func(t *testing.T) {
			s := twoHeld(t)
			args := verb.Args{"queue": "research"}
			for k, v := range c.args {
				args[k] = v
			}
			s.must(s.tyrant, c.op, args)
			if got := s.state(1); got != c.after {
				t.Errorf("%s with queue= left i1 %s, want %s", c.op, got, c.after)
			}
		})
	}
	// A batch names the item that is elsewhere.
	s := twoHeld(t)
	a := s.do(s.tyrant, "release", verb.Args{"items": []any{1, 2}, "queue": "research"})
	verbtest.Want(t, a, obs.Conflict)
	has(t, a.Render(), "i2 is in queue writing, not research")
	if s.state(1) != "taken" || s.state(2) != "taken" {
		t.Errorf("a refused batch released something")
	}
	// No ids with queue= releases only that queue's items.
	s = twoHeld(t)
	has(t, s.must(s.tyrant, "release", verb.Args{"queue": "research"}).Render(), "queue release  i1")
	if s.state(1) != "waiting" || s.state(2) != "taken" {
		t.Errorf("release queue=research left i1 %s and i2 %s, want waiting and taken", s.state(1), s.state(2))
	}
	has(t, s.must(s.tyrant, "release", verb.Args{"queue": "research"}).Render(), "you hold no items in queue research")
	// Help lists it last, as a check, never as needed.
	for _, c := range ops {
		o, _ := queue.Verb.Find(c.op)
		last := o.Args[len(o.Args)-1]
		if last.Name != "queue" || last.Required || !strings.HasPrefix(last.Summary, "Optional check") {
			t.Errorf("%s lists queue= as %+v, want it last and optional", c.op, last)
		}
	}
}

// No take suggests a number.
func TestNoTakeSuggestsANumber(t *testing.T) {
	s := newScene(t)
	s.line()
	s.must(s.human, "add", verb.Args{"queue": "research", "payload": "Hooli"})
	calls := verbtest.Read(s.World, func(ctx context.Context, conn *sql.Conn) ([]answer.Call, error) {
		_, c, err := queue.Plate(ctx, conn, tyrantCaller(), s.Clock.Now())
		return c, err
	})
	var all []string
	for _, c := range calls {
		all = append(all, c.String())
	}
	has(t, strings.Join(all, "\n"), "queue op=take queue=research n=… request_id=<new>")
	list := s.must(s.tyrant, "list", verb.Args{}).Render()
	has(t, list, "n=…")
	hasNot(t, list, "n=3")
}

// A take of several shows the batch extend call.
func TestATakeOfSeveralShowsTheBatchExtend(t *testing.T) {
	s := newScene(t)
	s.line()
	for _, c := range []string{"Hooli", "Initech", "Umbrella", "Globex"} {
		s.must(s.human, "add", verb.Args{"queue": "research", "payload": c})
	}
	three := s.must(s.tyrant, "take", verb.Args{"queue": "research", "n": 3, "request_id": "a"}).Render()
	has(t, three, "queue op=extend items=[1,2,3] note=…")
	hasNot(t, three, "queue op=extend id=")
	s.must(s.tyrant, "release", verb.Args{})
	four := s.must(s.tyrant, "take", verb.Args{"queue": "research", "n": 4, "request_id": "b"}).Render()
	has(t, four, "queue op=extend items=[1,2,3,…] note=…")
	one := newScene(t)
	one.line()
	one.must(one.human, "add", verb.Args{"queue": "research", "payload": "Hooli"})
	has(t, one.must(one.tyrant, "take", verb.Args{"queue": "research", "request_id": "a"}).Render(), "queue op=extend id=1 note=…")

	// The plate, when a lease has lapsed on several held.
	s.Clock.Advance(31 * time.Minute)
	plate := verbtest.Read(s.World, func(ctx context.Context, conn *sql.Conn) (string, error) {
		p, _, err := queue.Plate(ctx, conn, tyrantCaller(), s.Clock.Now())
		return p, err
	})
	has(t, plate, "a lease has lapsed: finish, or extend (queue op=extend items=[1,2,3,…])")
}

// An empty take says who last added, when, and how many in all; a take that
// finds work does not.
func TestAnEmptyTakeSaysWhatSupplyItHas(t *testing.T) {
	s := newScene(t)
	s.line()
	s.must(s.human, "add", verb.Args{"queue": "research", "payload": "Hooli"})
	took := s.must(s.tyrant, "take", verb.Args{"queue": "research", "request_id": "a"}).Render()
	hasNot(t, took, "supply:")
	s.Clock.Advance(14 * time.Minute)
	empty := s.must(s.tyrant, "take", verb.Args{"queue": "research", "request_id": "b"}).Render()
	has(t, empty, "1 taken (you hold 1 item)", "\nsupply: last added by @human 14 minutes ago, 1 in all")

	fresh := s.must(s.tyrant, "take", verb.Args{"queue": "writing", "request_id": "d"}).Render()
	has(t, fresh, "supply: nothing has ever been added")
}
