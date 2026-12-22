package tailnet

import (
	"context"
	"fmt"
	"log"
	"regexp"
	"strings"
	"sync"
	"time"

	"tailscale.com/envknob"
	"tailscale.com/logtail"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

// The helper's standard error ends up in tyrant's log file. Sign-in links, auth keys and
// private keys must never reach it, so every line the helper or the library writes goes
// through redact first. Links are dropped whole: the sign-in link is only ever given out
// over the private socket.
var (
	linkRE   = regexp.MustCompile(`https?://\S+`)
	secretRE = regexp.MustCompile(`(?i)\b(tskey|privkey|nlpriv|discokey|nodekey|mkey)[-:][0-9A-Za-z_\-]+`)
)

func redact(s string) string {
	s = linkRE.ReplaceAllString(s, "[link hidden]")
	return secretRE.ReplaceAllString(s, "[key hidden]")
}

// redactedLogf writes redacted lines through obs.Log.
func redactedLogf(prefix string) func(string, ...any) {
	return func(format string, args ...any) {
		obs.Log(context.Background()).Info(redact(prefix + fmt.Sprintf(format, args...)))
	}
}

// setLogUpload decides, once and before the library starts, whether Tailscale's own
// diagnostic logs are uploaded. Off is tyrant's default: logtail.Disable is a process-wide
// switch that makes the uploader drop every entry (nothing is buffered to disk either),
// and the no-logs-no-support knob tells the coordination server so and keeps network flow
// logging off. The price is that Tailscale's support cannot see this device's logs.
func setLogUpload(on bool) {
	if on {
		return
	}
	logtail.Disable()
	envknob.SetNoLogsNoSupport()
}

// logLimiter keeps what callers can make the helper log to a few lines a minute, however
// many requests they send. Each kind of line (a fixed text from this code, never one a
// caller chose) is logged the first time it happens; repeats within the interval are
// counted and reported in one line at its end. A kind that stays quiet for a whole
// interval is forgotten, so the next occurrence is logged at once again.
type logLimiter struct {
	logf  func(string, ...any)
	every time.Duration

	mu     sync.Mutex
	counts map[string]int
	timer  *time.Timer
}

func newLogLimiter(logf func(string, ...any), every time.Duration) *logLimiter {
	return &logLimiter{logf: logf, every: every, counts: map[string]int{}}
}

func (l *logLimiter) note(kind string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if n, seen := l.counts[kind]; seen {
		l.counts[kind] = n + 1
		return
	}
	l.counts[kind] = 0
	l.logf("%s (repeats are counted)", kind)
	if l.timer == nil {
		l.timer = time.AfterFunc(l.every, l.flush)
	}
}

func (l *logLimiter) flush() {
	l.mu.Lock()
	defer l.mu.Unlock()
	for kind, n := range l.counts {
		if n == 0 {
			delete(l.counts, kind)
			continue
		}
		l.logf("%s: %d more times in the last %v", kind, n, l.every)
		l.counts[kind] = 0
	}
	l.timer = nil
	if len(l.counts) > 0 {
		l.timer = time.AfterFunc(l.every, l.flush)
	}
}

// limitedWriter is net/http's ErrorLog output (TLS handshake failures, malformed
// requests: things a caller can cause at will), counted as one kind. The first line of
// each interval is passed on as written (redacted by the standard logger).
type limitedWriter struct {
	l    *logLimiter
	kind string
}

func (w limitedWriter) Write(p []byte) (int, error) {
	w.l.mu.Lock()
	_, seen := w.l.counts[w.kind]
	w.l.mu.Unlock()
	if !seen {
		w.l.logf("%s", strings.TrimSpace(string(p)))
	}
	w.l.note(w.kind)
	return len(p), nil
}

func newLimitedLogger(l *logLimiter, kind string) *log.Logger {
	return obs.StdLogger(limitedWriter{l: l, kind: kind})
}
