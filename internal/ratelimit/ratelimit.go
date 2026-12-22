// Package ratelimit caps calls per key in fixed windows, per machine and in
// memory. The key is whatever is counted: a caller's address for one-time
// code redemptions, failed credentials and visitors' reads; a bot's PAT, a
// workspace or a signed-in human for calls (internal/limits has the
// numbers).
package ratelimit

import (
	"sync"
	"time"
)

// Limiter allows at most max attempts per key in each fixed window.
// With several machines the cap is multiplied by their number.
type Limiter struct {
	max    int
	window time.Duration
	now    func() time.Time

	mu   sync.Mutex
	seen map[string]*bucket
}

type bucket struct {
	start time.Time
	n     int
}

// maxTracked bounds memory: past it, windows that have ended are swept.
const maxTracked = 10000

// New makes a Limiter; now is time.Now when nil.
func New(max int, window time.Duration, now func() time.Time) *Limiter {
	if now == nil {
		now = time.Now
	}
	return &Limiter{max: max, window: window, now: now, seen: map[string]*bucket{}}
}

// Max is the cap per window.
func (l *Limiter) Max() int { return l.max }

// Allow records an attempt for key and reports whether it is within the cap.
func (l *Limiter) Allow(key string) bool {
	ok, _ := l.Take(key)
	return ok
}

// Take records an attempt for key and reports whether it is within the cap
// and, when it is not, how long until the window ends and attempts are
// allowed again.
func (l *Limiter) Take(key string) (ok bool, wait time.Duration) { return l.TakeUpTo(key, l.max) }

// TakeUpTo is Take against a lower cap for this one key and call (a demo
// workspace's half caps), counted in the same window.
func (l *Limiter) TakeUpTo(key string, max int) (ok bool, wait time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	b := l.bucket(key, now)
	b.n++
	if b.n <= max {
		return true, 0
	}
	return false, b.start.Add(l.window).Sub(now)
}

func (l *Limiter) bucket(key string, now time.Time) *bucket {
	if len(l.seen) >= maxTracked {
		for k, b := range l.seen {
			if now.Sub(b.start) >= l.window {
				delete(l.seen, k)
			}
		}
	}
	b, ok := l.seen[key]
	if !ok || now.Sub(b.start) >= l.window {
		b = &bucket{start: now}
		l.seen[key] = b
	}
	return b
}

// Seconds is a wait in whole seconds, rounded up and never less than one,
// as a caller is told it.
func Seconds(wait time.Duration) int {
	s := int((wait + time.Second - 1) / time.Second)
	return max(s, 1)
}
