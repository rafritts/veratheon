// Package membudget admits work against the memory of the machine it runs
// on (VERATHEON_APP.md section 6, "The machine's memory"). The service runs
// on 512 MB machines, and everything it admits at one moment must fit with
// room to spare, by construction rather than by hoping the garbage
// collector keeps up:
//
//   - SQLite's memory is a fixed arena (sqlite.HeapBytes), which it can
//     never pass.
//   - Work whose size grows with its input either streams through disk
//     (a change's rows, uploads, exports, workspace files) or takes its
//     size from Machine before it holds it: every request, every SQL turn,
//     a note load, the rows a table Rule is checked against.
//   - What no reservation covers is the runtime and the idle service,
//     measured (Baseline).
//
// A reservation that does not fit within its wait is refused with
// obs.RateLimited, which tells the bot to send the same call again in a
// few seconds; nothing is done. Work that could never fit is refused with
// obs.TooLarge.
package membudget

import (
	"context"
	"strconv"
	"sync"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

// The machine's memory, in bytes. GOMEMLIMIT in fly.toml is GoLimit;
// change them together.
const (
	// MachineBytes is the most the service plans to hold resident, of the
	// 512 MB machine. The rest is the kernel, Fly's init and the page
	// cache: the kernel killed the process at 414 MB resident (hosted
	// check 10, 2026-12-14), so this leaves about 90 MB below that.
	MachineBytes = 320 << 20
	// SQLiteBytes is SQLite's arena (sqlite.HeapBytes).
	SQLiteBytes = 96 << 20
	// Baseline is the service with nothing admitted: the runtime, code and
	// data, goroutines and idle connections, with garbage collector room.
	Baseline = 48 << 20
	// WorkBytes is what admitted work may hold at once in the Go heap.
	WorkBytes = MachineBytes - SQLiteBytes - Baseline
	// GoLimit is the Go runtime's own limit (GOMEMLIMIT): the baseline and
	// the work, so the collector runs before the heap passes them.
	GoLimit = Baseline + WorkBytes
)

// Budget is a count of bytes that work takes and gives back.
type Budget struct {
	mu      sync.Mutex
	total   int64
	free    int64
	changed chan struct{} // closed and replaced whenever bytes come back
	peak    int64
}

// New makes a budget of total bytes.
func New(total int64) *Budget {
	return &Budget{total: total, free: total, changed: make(chan struct{})}
}

// Machine is the one budget of this process.
var Machine = New(WorkBytes)

// Take reserves n bytes, waiting at most wait (and never past ctx) for
// them to come free, and returns the function that gives them back,
// which may be called more than once. Refused with obs.RateLimited.
func (b *Budget) Take(ctx context.Context, n int64, wait time.Duration, what string) (release func(), err error) {
	if n <= 0 {
		return func() {}, nil
	}
	var t *time.Timer
	for {
		b.mu.Lock()
		if n <= b.free {
			b.free -= n
			b.peak = max(b.peak, b.total-b.free)
			b.mu.Unlock()
			if t != nil {
				t.Stop()
			}
			var once sync.Once
			return func() { once.Do(func() { b.give(n) }) }, nil
		}
		ch := b.changed
		b.mu.Unlock()
		if n > b.total {
			return nil, refused(what, n, b.total)
		}
		if t == nil {
			t = time.NewTimer(wait)
		}
		select {
		case <-ch:
		case <-t.C:
			return nil, refused(what, n, b.total)
		case <-ctx.Done():
			t.Stop()
			return nil, refused(what, n, b.total)
		}
	}
}

func (b *Budget) give(n int64) {
	b.mu.Lock()
	b.free += n
	close(b.changed)
	b.changed = make(chan struct{})
	b.mu.Unlock()
}

// Used is the bytes reserved now, and the most reserved at once.
func (b *Budget) Used() (now, peak int64) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.total - b.free, b.peak
}

// A Hold is a reservation that grows as work finds it needs more, for work
// whose size is only known as it goes (the rows a table Rule checks).
type Hold struct {
	b        *Budget
	ctx      context.Context
	wait     time.Duration
	what     string
	releases []func()
	held     int64
	pending  int64
}

// holdStep is how much a Hold takes at a time.
const holdStep = 1 << 20

// Hold starts an empty reservation.
func (b *Budget) Hold(ctx context.Context, wait time.Duration, what string) *Hold {
	return &Hold{b: b, ctx: ctx, wait: wait, what: what}
}

// Grow accounts n more bytes, taking them from the budget a step at a time.
func (h *Hold) Grow(n int64) error {
	h.pending += n
	for h.pending > h.held {
		rel, err := h.b.Take(h.ctx, holdStep, h.wait, h.what)
		if err != nil {
			return err
		}
		h.releases = append(h.releases, rel)
		h.held += holdStep
	}
	return nil
}

// Release gives back everything the Hold took.
func (h *Hold) Release() {
	for _, r := range h.releases {
		r()
	}
	h.releases, h.held, h.pending = nil, 0, 0
}

func refused(what string, n, total int64) error {
	if n > total {
		return obs.E(obs.TooLarge, "more memory than the machine lets one call hold: "+what, busy{need: n, total: total})
	}
	return obs.E(obs.RateLimited, "machine memory budget full: "+what, busy{need: n, total: total})
}

// busy is the refusal's sentence.
type busy struct{ need, total int64 }

func (b busy) Error() string {
	return "needs " + strconv.FormatInt(b.need, 10) + " of " + strconv.FormatInt(b.total, 10) + " bytes"
}

func (b busy) Say() string {
	if b.need > b.total {
		return "This call would hold more memory than this machine lets any call hold. Nothing was done; split the work into smaller calls."
	}
	return "This machine is busy: the work running now holds the memory this call needs. Nothing was done; send the same call again in a few seconds."
}
