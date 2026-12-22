package logread

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

// Options is everything a command needs. Run fills it from the command line.
type Options struct {
	Files  []string // explicit inputs; empty means the default two
	Stdin  bool
	In     io.Reader
	Out    io.Writer
	ErrOut io.Writer

	Since string // "15m", "2h", "1d", an RFC 3339 time, or "all"
	JSON  bool
	Full  bool

	Verb, Workspace, Outcome, Service, Caller string
	Over                                      time.Duration
	N                                         int

	Root      string // repo root; default inputs and stack paths are relative to it
	Module    string // Go module path, for trimming stacks to this module's frames
	PollEvery time.Duration
	Now       func() time.Time
}

const usage = `usage: vthlog <command> [flags]

  errors [--since 15m]                 error lines and failed calls, oldest first
  trace <request_id>                   every line for one request, as a timeline
  tail [--verb v] [--workspace id] [--outcome o] [--service s] [--caller k]   follow, filtered
  slow [--over 2s] [--since 1h]        slow calls with their storage breakdown
  calls [--workspace id] [--caller k] [--since 1h] [-n 50]   recent call lines
  stats [--since 1h]                   counts, durations and refusals by verb/op

common flags:
  --file path   read this file instead of the defaults (repeatable)
  --stdin       read JSON lines from stdin (envelopes with a "message" field are unwrapped)
  --json        print matching lines unchanged instead of text
  --full        show whole stacks
`

type fileList []string

func (f *fileList) String() string     { return strings.Join(*f, ",") }
func (f *fileList) Set(v string) error { *f = append(*f, v); return nil }

// Run is vthlog's whole command line. It returns the process exit code.
func Run(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" || args[0] == "help" {
		_, _ = io.WriteString(stdout, usage)
		return 0
	}
	cmd, rest := args[0], args[1:]
	o := &Options{In: stdin, Out: stdout, ErrOut: stderr, PollEvery: 250 * time.Millisecond, Now: time.Now}
	fs := flag.NewFlagSet("vthlog "+cmd, flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { _, _ = io.WriteString(stderr, usage) }
	var files fileList
	fs.Var(&files, "file", "log file to read (repeatable)")
	fs.BoolVar(&o.Stdin, "stdin", false, "read JSON lines from stdin")
	fs.StringVar(&o.Since, "since", "", "how far back: 15m, 2h, 1d, an RFC 3339 time, or all")
	fs.BoolVar(&o.JSON, "json", false, "print matching lines unchanged")
	fs.BoolVar(&o.Full, "full", false, "show whole stacks")
	fs.StringVar(&o.Verb, "verb", "", "only this verb")
	fs.StringVar(&o.Workspace, "workspace", "", "only this workspace id")
	fs.StringVar(&o.Outcome, "outcome", "", "only this outcome: ok, refused, retry, invalid, failed")
	fs.StringVar(&o.Service, "service", "", "only this service: app, web, web-client")
	fs.StringVar(&o.Caller, "caller", "", "only this caller kind: bot, guest, human, developer, support, service")
	fs.DurationVar(&o.Over, "over", 2*time.Second, "slow threshold")
	fs.IntVar(&o.N, "n", 50, "how many calls to show")

	// Flags may come before or after the positional request id.
	var positional []string
	for {
		if err := fs.Parse(rest); err != nil {
			return 2
		}
		if fs.NArg() == 0 {
			break
		}
		positional = append(positional, fs.Arg(0))
		rest = fs.Args()[1:]
	}
	o.Files = files
	o.Root = findRoot()
	o.Module = moduleOf(o.Root)

	var err error
	switch cmd {
	case "errors":
		err = o.Errors(ctx)
	case "trace":
		if len(positional) != 1 {
			_, _ = fmt.Fprintln(stderr, "vthlog trace needs exactly one request id")
			return 2
		}
		err = o.Trace(ctx, positional[0])
	case "tail":
		err = o.Tail(ctx)
	case "slow":
		err = o.Slow(ctx)
	case "calls":
		err = o.Calls(ctx)
	case "stats":
		err = o.Stats(ctx)
	default:
		_, _ = fmt.Fprintf(stderr, "vthlog: unknown command %q\n\n%s", cmd, usage)
		return 2
	}
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "vthlog %s: %v\n", cmd, err)
		if obs.CodeOf(err) == obs.BadRequest {
			return 2
		}
		return 1
	}
	return 0
}

// files is the inputs to read: the explicit ones, or the app's and the web
// app's log files relative to the repo root.
func (o *Options) files() []string {
	if len(o.Files) > 0 {
		return o.Files
	}
	return []string{
		filepath.Join(o.Root, "var", "log", "app.jsonl"),
		filepath.Join(o.Root, "..", "veratheon-web", "var", "log", "web.jsonl"),
	}
}

// display shortens a path for messages: relative to the working directory
// when that is shorter.
func (o *Options) display(path string) string {
	wd, err := os.Getwd()
	if err != nil {
		return path
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return path
	}
	if rel, err := filepath.Rel(wd, abs); err == nil && len(rel) < len(abs) {
		return rel
	}
	return abs
}

// window turns --since (or the command's default) into a start time and the
// words used in summaries. A zero time means no limit.
func (o *Options) window(def string) (time.Time, string, error) {
	s := o.Since
	if s == "" {
		s = def
	}
	if s == "" || s == "all" || s == "0" {
		return time.Time{}, "in the logs", nil
	}
	if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
		return t, "since " + t.Local().Format("01-02 15:04:05"), nil
	}
	d, err := parseSpan(s)
	if err != nil {
		return time.Time{}, "", obs.Ef(obs.BadRequest, err, "parse --since")
	}
	return o.Now().Add(-d), "in the last " + s, nil
}

// parseSpan is time.ParseDuration plus a "d" suffix for days.
func parseSpan(s string) (time.Duration, error) {
	if days, ok := strings.CutSuffix(s, "d"); ok {
		n, err := strconv.ParseFloat(days, 64)
		if err != nil {
			return 0, err
		}
		return time.Duration(n * 24 * float64(time.Hour)), nil
	}
	return time.ParseDuration(s)
}

// findRoot walks up from the working directory to the directory holding
// go.mod, falling back to the working directory.
func findRoot() string {
	wd, err := os.Getwd()
	if err != nil {
		return "."
	}
	for dir := wd; ; dir = filepath.Dir(dir) {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		if filepath.Dir(dir) == dir {
			return wd
		}
	}
}

// moduleOf reads the module path from root/go.mod.
func moduleOf(root string) string {
	b, err := os.ReadFile(filepath.Join(root, "go.mod"))
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(b), "\n") {
		if m, ok := strings.CutPrefix(strings.TrimSpace(line), "module "); ok {
			return strings.TrimSpace(m)
		}
	}
	return ""
}
