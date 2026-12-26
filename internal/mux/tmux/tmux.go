// Package tmux drives tmux 3.4+ over subprocesses and control-mode pipes.
// It normalises UTF-8 locale, decodes #{q:...} format output identically
// across tmux 3.4–3.8+, parses %output / %extended-output frames, and
// isolates new tmux servers in a systemd user scope when running as a
// systemd unit so restarting the service never closes user sessions.
package tmux

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/rafritts/veratheon/internal/obs"
)

// Client wraps tmux invocation with an optional private socket (-L).
type Client struct {
	Bin         string
	Socket      string
	Version     [2]int
	VersionText string
	SendKeysK   bool
	PaneColours bool
	UseScope    bool
	env         []string
}

var (
	verRe    = regexp.MustCompile(`(\d+)\.(\d+)`)
	socketRe = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,64}$`)
	noSrvRe  = regexp.MustCompile(`(?i)no server running|error connecting|no such file`)
)

// New locates tmux, reads its version, and prepares a clean environment
// (never inheriting $TMUX / $TMUX_PANE and guaranteeing a UTF-8 locale).
func New(bin, socket string) (*Client, error) {
	if socket != "" && !socketRe.MatchString(socket) {
		return nil, obs.E(obs.BadRequest, "tmux socket may only contain letters, digits, _ . -", nil)
	}
	if bin == "" {
		bin = findBin()
	}
	env := cleanEnv(os.Environ())
	c := &Client{Bin: bin, Socket: socket, env: env}
	c.Version, c.VersionText = c.readVersion()
	c.SendKeysK = c.VersionAtLeast(3, 8)
	c.PaneColours = c.VersionAtLeast(3, 5) && os.Getenv("VERATHEON_TMUX_PANE_COLOURS") != "0"
	c.UseScope = probeScope(env)
	return c, nil
}

func findBin() string {
	for _, k := range []string{"VERATHEON_TMUX_BIN", "TMUX_BIN"} {
		if v := os.Getenv(k); v != "" {
			return v
		}
	}
	for _, p := range []string{"/opt/homebrew/bin/tmux", "/usr/local/bin/tmux", "/usr/bin/tmux"} {
		if st, err := os.Stat(p); err == nil && !st.IsDir() && st.Mode()&0o111 != 0 {
			return p
		}
	}
	return "tmux"
}

func cleanEnv(environ []string) []string {
	out := make([]string, 0, len(environ)+1)
	var lcAll, lcCtype, lang string
	for _, kv := range environ {
		k, v, ok := strings.Cut(kv, "=")
		if !ok || k == "TMUX" || k == "TMUX_PANE" {
			continue
		}
		switch k {
		case "LC_ALL":
			lcAll = v
		case "LC_CTYPE":
			lcCtype = v
		case "LANG":
			lang = v
		}
		out = append(out, kv)
	}
	effective := lang
	if lcCtype != "" {
		effective = lcCtype
	}
	if lcAll != "" {
		effective = lcAll
	}
	if !strings.Contains(strings.ToLower(effective), "utf") {
		filtered := out[:0]
		for _, kv := range out {
			k, _, _ := strings.Cut(kv, "=")
			if k == "LC_ALL" || k == "LC_CTYPE" || k == "LANG" {
				continue
			}
			filtered = append(filtered, kv)
		}
		out = append(filtered, "LANG=en_US.UTF-8")
	}
	return out
}

func (c *Client) readVersion() ([2]int, string) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, c.Bin, "-V")
	cmd.Env = c.env
	out, err := cmd.Output()
	if err != nil {
		return [2]int{}, ""
	}
	txt := strings.TrimSpace(string(out))
	if len(txt) > 40 {
		txt = txt[:40]
	}
	m := verRe.FindStringSubmatch(txt)
	if len(m) != 3 {
		return [2]int{}, txt
	}
	maj, _ := strconv.Atoi(m[1])
	min, _ := strconv.Atoi(m[2])
	return [2]int{maj, min}, txt
}

// VersionAtLeast reports whether tmux is at least major.minor.
func (c *Client) VersionAtLeast(major, minor int) bool {
	return c.Version[0] > major || (c.Version[0] == major && c.Version[1] >= minor)
}

func probeScope(env []string) bool {
	if os.Getenv("INVOCATION_ID") == "" {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "systemd-run", "--user", "--scope", "--quiet", "--collect", "--description=Veratheon tmux server", "--", "true")
	cmd.Env = env
	return cmd.Run() == nil
}

// ExecError carries tmux's stderr alongside the underlying process error.
type ExecError struct {
	Err    error
	Stderr string
}

func (e *ExecError) Error() string {
	if e.Stderr != "" {
		return fmt.Sprintf("tmux: %s", e.Stderr)
	}
	return e.Err.Error()
}

func (e *ExecError) Unwrap() error { return e.Err }

// IsNoServer reports whether err indicates that no tmux server is running.
func IsNoServer(err error) bool {
	var ee *ExecError
	if errors.As(err, &ee) {
		return noSrvRe.MatchString(ee.Stderr)
	}
	return err != nil && noSrvRe.MatchString(err.Error())
}

// RunOpts configures a single tmux CLI execution.
type RunOpts struct {
	Input        string
	Timeout      time.Duration
	StartsServer bool
}

func (c *Client) socketArgs() []string {
	if c.Socket == "" {
		return nil
	}
	return []string{"-L", c.Socket}
}

// Run executes one tmux command (or command list) and returns stdout.
func (c *Client) Run(ctx context.Context, args []string, opts RunOpts) (string, error) {
	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	argv := append(c.socketArgs(), args...)
	file := c.Bin
	fileArgs := argv
	if opts.StartsServer && c.UseScope {
		file = "systemd-run"
		fileArgs = append([]string{"--user", "--scope", "--quiet", "--collect", "--description=Veratheon tmux server", "--", c.Bin}, argv...)
	}
	cmd := exec.CommandContext(ctx, file, fileArgs...)
	cmd.Env = c.env
	if opts.Input != "" {
		cmd.Stdin = strings.NewReader(opts.Input)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return "", &ExecError{Err: err, Stderr: strings.TrimSpace(stderr.String())}
	}
	return stdout.String(), nil
}

// RunFields executes a tmux command accepting -F and decodes each row via #{q:...}.
func (c *Client) RunFields(ctx context.Context, args, names []string) ([][]string, error) {
	full := make([]string, 0, len(args)+2)
	full = append(full, args...)
	full = append(full, "-F", FieldsFormat(names))
	out, err := c.Run(ctx, full, RunOpts{})
	if err != nil {
		if IsNoServer(err) {
			return nil, nil
		}
		return nil, err
	}
	return ParseFields([]byte(out)), nil
}

// ControlProcess wraps a running `tmux -C` control-mode child process.
type ControlProcess struct {
	Cmd    *exec.Cmd
	Stdin  io.WriteCloser
	Stdout io.ReadCloser
	Stderr io.ReadCloser
	mu     sync.Mutex
	closed bool
}

// ControlClient starts `tmux -C <args>` over plain stdin/stdout pipes.
func (c *Client) ControlClient(args []string) (*ControlProcess, error) {
	argv := append(c.socketArgs(), "-C")
	argv = append(argv, args...)
	cmd := exec.Command(c.Bin, argv...)
	cmd.Env = c.env
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		_ = stdin.Close()
		return nil, err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		_ = stdin.Close()
		_ = stdout.Close()
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		_ = stdin.Close()
		_ = stdout.Close()
		_ = stderr.Close()
		return nil, err
	}
	return &ControlProcess{Cmd: cmd, Stdin: stdin, Stdout: stdout, Stderr: stderr}, nil
}

// PID returns the child process ID, or 0 if not started.
func (p *ControlProcess) PID() int {
	if p == nil || p.Cmd == nil || p.Cmd.Process == nil {
		return 0
	}
	return p.Cmd.Process.Pid
}

// WriteLine writes one control command line atomically.
func (p *ControlProcess) WriteLine(line string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return io.ErrClosedPipe
	}
	_, err := io.WriteString(p.Stdin, line+"\n")
	return err
}

// Close closes stdin and kills the process if it does not exit quickly.
func (p *ControlProcess) Close() {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return
	}
	p.closed = true
	_ = p.Stdin.Close()
	p.mu.Unlock()
	go func() {
		time.Sleep(500 * time.Millisecond)
		if p.Cmd != nil && p.Cmd.Process != nil {
			_ = p.Cmd.Process.Kill()
		}
	}()
}
