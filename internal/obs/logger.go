// Package obs is how the service says what it did: one log shape, one error
// type, one line per call. See CODING_PLAN section 4 and CLAUDE.md.
//
// Logs are content-free. Nothing a customer or a bot wrote goes into a log
// line unless Dev is on, and Dev is never on in a deployed service.
package obs

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"sync/atomic"
)

// Config sets up logging for one process.
type Config struct {
	Service string // "app", "vthlog"
	Version string
	Machine string // Fly machine id, or the host name locally
	// Dev allows content (arguments, SQL text) in log lines. Local only.
	Dev bool
	// LogFile, when set, receives every line in addition to stdout.
	LogFile string
	// Out replaces stdout. Tests use it.
	Out io.Writer
}

var (
	logger atomic.Pointer[slog.Logger]
	dev    atomic.Bool
)

func init() {
	logger.Store(slog.New(slog.NewJSONHandler(os.Stdout, nil)))
}

// Init installs the process logger. It returns a function that closes the
// log file, if one was opened.
func Init(cfg Config) (closeFn func(), err error) {
	var out io.Writer = os.Stdout
	if cfg.Out != nil {
		out = cfg.Out
	}
	closeFn = func() {}
	if cfg.LogFile != "" {
		if err := os.MkdirAll(filepath.Dir(cfg.LogFile), 0o755); err != nil {
			return nil, E(Internal, "create log directory", err)
		}
		f, err := os.OpenFile(cfg.LogFile, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
		if err != nil {
			return nil, E(Internal, "open log file", err)
		}
		out = io.MultiWriter(out, f)
		closeFn = func() { _ = f.Close() }
	}
	level := slog.LevelInfo
	if cfg.Dev {
		level = slog.LevelDebug
	}
	h := slog.NewJSONHandler(out, &slog.HandlerOptions{Level: level, ReplaceAttr: rename})
	l := slog.New(h).With("service", cfg.Service, "version", cfg.Version, "machine", cfg.Machine)
	logger.Store(l)
	dev.Store(cfg.Dev)
	return closeFn, nil
}

// rename gives the built-in fields the names every Veratheon service uses.
func rename(_ []string, a slog.Attr) slog.Attr {
	if a.Key == slog.MessageKey {
		a.Key = "event"
	}
	return a
}

// Dev reports whether content may appear in logs.
func Dev() bool { return dev.Load() }

// Log returns the process logger with the call's identifying fields, if ctx
// carries a call. Use it for events inside a call; the call line itself is
// written by Call.End.
func Log(ctx context.Context) *slog.Logger {
	l := logger.Load()
	if c := CallFrom(ctx); c != nil {
		return l.With("request_id", c.RequestID, "workspace", c.Workspace)
	}
	return l
}

// Event writes one named, content-free line outside any call: start-up,
// eviction, a scheduled job.
func Event(ctx context.Context, name string, args ...any) {
	Log(ctx).Info(name, args...)
	publishEvent(ctx, name, args)
}

// Fail writes an error line with its code, cause chain and stack. Call.End
// does this for the call's own error; use Fail for failures that do not end
// a call, such as a background job.
func Fail(ctx context.Context, what string, err error) {
	Log(ctx).Error("error",
		"what", what,
		"code", string(CodeOf(err)),
		"err", err.Error(),
		"stack", StackOf(err),
	)
}

// Content attaches a value that is customer or bot content. It is logged
// only when Dev is on; otherwise the attribute is dropped.
func Content(key string, value any) slog.Attr {
	if !Dev() {
		return slog.Attr{}
	}
	return slog.Any(key, value)
}
