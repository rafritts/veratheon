package obs

import (
	"context"
	"sync"
	"sync/atomic"
	"time"
)

// Ended is a call as it finished: exactly what the call line carries apart
// from the request id and attributes set with Set. It has no free-text
// field. Operational events are built from it (internal/opsevents).
type Ended struct {
	At          time.Time
	Door        string
	Workspace   string
	CallerKind  string
	Rank        string
	Verb, Op    string
	Code        Code
	Duration    time.Duration
	Storage     Storage
	Counts      Counts
	Shape       string
	AnswerBytes int64
}

// Named is an event written with Event: its name and, when it named one,
// the workspace. Its other attributes are not passed on.
type Named struct {
	Name      string
	Workspace string
	// Attempt is the "attempt" attribute, for events that count tries.
	Attempt int
}

// Hooks are called synchronously, on the goroutine that ended the call or
// wrote the event, so each must return at once and never block.
type hooks struct {
	calls  map[int]func(Ended)
	events map[int]func(context.Context, Named)
}

var (
	hooksMu sync.Mutex
	nextID  int
	current atomic.Pointer[hooks]
)

// OnCallEnd registers fn to be told of every call as it ends, from every
// door. It returns the function that removes it.
func OnCallEnd(fn func(Ended)) (remove func()) {
	return register(func(h *hooks, id int) { h.calls[id] = fn })
}

// OnEvent registers fn to be told of every named event (Event). It returns
// the function that removes it.
func OnEvent(fn func(context.Context, Named)) (remove func()) {
	return register(func(h *hooks, id int) { h.events[id] = fn })
}

func register(add func(*hooks, int)) func() {
	hooksMu.Lock()
	defer hooksMu.Unlock()
	nextID++
	id := nextID
	next := clone()
	add(next, id)
	current.Store(next)
	return func() {
		hooksMu.Lock()
		defer hooksMu.Unlock()
		next := clone()
		delete(next.calls, id)
		delete(next.events, id)
		current.Store(next)
	}
}

func clone() *hooks {
	h := &hooks{calls: map[int]func(Ended){}, events: map[int]func(context.Context, Named){}}
	if old := current.Load(); old != nil {
		for k, v := range old.calls {
			h.calls[k] = v
		}
		for k, v := range old.events {
			h.events[k] = v
		}
	}
	return h
}

func publishCall(e Ended) {
	if h := current.Load(); h != nil {
		for _, fn := range h.calls {
			fn(e)
		}
	}
}

func publishEvent(ctx context.Context, name string, args []any) {
	h := current.Load()
	if h == nil || len(h.events) == 0 {
		return
	}
	n := Named{Name: name}
	if c := CallFrom(ctx); c != nil {
		n.Workspace = c.Workspace
	}
	for i := 0; i+1 < len(args); i += 2 {
		switch args[i] {
		case "workspace":
			if s, ok := args[i+1].(string); ok {
				n.Workspace = s
			}
		case "attempt":
			if v, ok := args[i+1].(int); ok {
				n.Attempt = v
			}
		}
	}
	for _, fn := range h.events {
		fn(ctx, n)
	}
}
