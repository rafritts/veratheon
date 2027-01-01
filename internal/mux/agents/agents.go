// Package agents detects which coding agent is running in a tmux pane by
// walking the pane's process tree from one `ps` snapshot.
package agents

import (
	"context"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Agent describes one known coding agent and how to identify its process.
type Agent struct {
	ID        string           `json:"id"`
	Label     string           `json:"label"`
	Icon      string           `json:"icon"`
	IconLight string           `json:"iconLight,omitempty"`
	Scale     float64          `json:"scale,omitempty"`
	Bins      []string         `json:"-"`
	Paths     []*regexp.Regexp `json:"-"`
	Not       *regexp.Regexp   `json:"-"`
}

// Known is the ordered list of recognised coding agents.
var Known = []Agent{
	{ID: "claude", Label: "Claude Code", Icon: "claude.svg", Bins: []string{"claude"},
		Paths: []*regexp.Regexp{regexp.MustCompile(`/claude/versions/`), regexp.MustCompile(`@anthropic-ai/claude-code`)}},
	{ID: "codex", Label: "Codex", Icon: "codex.svg", IconLight: "codex-on-light.svg", Bins: []string{"codex"},
		Paths: []*regexp.Regexp{regexp.MustCompile(`@openai/codex`), regexp.MustCompile(`/codex/codex(\s|$)`)}},
	{ID: "gemini", Label: "Gemini CLI", Icon: "gemini.png", Bins: []string{"gemini"},
		Paths: []*regexp.Regexp{regexp.MustCompile(`@google/gemini-cli`)}},
	{ID: "antigravity", Label: "Antigravity", Icon: "antigravity.svg", Bins: []string{"agy", "antigravity"},
		Paths: []*regexp.Regexp{regexp.MustCompile(`antigravity-cli/`)}},
	{ID: "opencode", Label: "OpenCode", Icon: "opencode.png", Bins: []string{"opencode"},
		Paths: []*regexp.Regexp{regexp.MustCompile(`opencode-ai/`)}},
	{ID: "cursor", Label: "Cursor Agent", Icon: "cursor.png", Bins: []string{"cursor-agent"},
		Paths: []*regexp.Regexp{regexp.MustCompile(`cursor-agent/`)}},
	{ID: "amp", Label: "Amp", Icon: "amp.svg", Bins: []string{"amp"},
		Paths: []*regexp.Regexp{regexp.MustCompile(`@sourcegraph/amp`)}},
	{ID: "aider", Label: "Aider", Icon: "aider.png", Bins: []string{"aider"},
		Paths: []*regexp.Regexp{regexp.MustCompile(`(^|\s)-m aider(\s|$)`)}},
	{ID: "pi", Label: "Pi", Icon: "pi.svg", Bins: []string{"pi"},
		Paths: []*regexp.Regexp{regexp.MustCompile(`pi-coding-agent`)}},
	{ID: "grok", Label: "Grok", Icon: "grok.png", Bins: []string{"grok", "gork"},
		Paths: []*regexp.Regexp{regexp.MustCompile(`^(?:\S*/)?grok-(?:\d+(?:\.\d+)*-)?(?:linux|macos|darwin)-\w+(?:\s|$)`)},
		Not:   regexp.MustCompile(`^\S+\s+(?:wrap|ssh)(?:\s|$)`)},
}

var (
	interpRe    = regexp.MustCompile(`^(node|bun|deno|python[\d.]*|ruby)$`)
	psLineRe    = regexp.MustCompile(`^\s*(\d+)\s+(\d+)\s(.*)$`)
	wrapperBins = map[string]bool{"env": true, "npx": true, "pnpx": true, "bunx": true}
	ignoreBins  = map[string]bool{
		"vim": true, "nvim": true, "vi": true, "nano": true, "emacs": true,
		"grep": true, "egrep": true, "fgrep": true, "rg": true, "ag": true,
		"cat": true, "less": true, "more": true, "head": true, "tail": true,
		"sed": true, "awk": true, "git": true, "man": true, "echo": true, "printf": true,
	}
	interpValueFlags = map[string]bool{
		"-r": true, "--require": true, "--import": true, "--loader": true,
		"--max-old-space-size": true, "-e": true, "--eval": true, "-p": true,
		"--print": true, "-c": true, "-m": true, "-W": true, "-X": true,
		"-I": true, "-C": true, "--config": true, "--env-file": true,
	}
)

func baseName(p string) string {
	if i := strings.LastIndexByte(p, '/'); i >= 0 {
		p = p[i+1:]
	}
	return strings.TrimPrefix(p, "-")
}

// Match returns the coding agent matching a command line, or nil.
func Match(args string) *Agent {
	tokens := strings.Fields(args)
	if len(tokens) == 0 {
		return nil
	}
	// Unwrap leading `env [VAR=VAL ...]`, `npx [flags]`, `bunx`, `pnpx`.
	start := 0
	for start < len(tokens) {
		b := baseName(tokens[start])
		if !wrapperBins[b] {
			break
		}
		start++
		for start < len(tokens) {
			t := tokens[start]
			if strings.HasPrefix(t, "-") {
				start++
				continue
			}
			if b == "env" && strings.Contains(t, "=") {
				start++
				continue
			}
			break
		}
	}
	if start >= len(tokens) {
		return nil
	}
	cmdTok := tokens[start]
	cmdName := baseName(cmdTok)
	if ignoreBins[cmdName] {
		return nil
	}
	names := []string{cmdName}
	pathTargets := []string{cmdTok}
	if interpRe.MatchString(cmdName) {
		skipNext := false
		for i := start + 1; i < len(tokens); i++ {
			tok := tokens[i]
			if skipNext {
				skipNext = false
				continue
			}
			if tok == "--" {
				if i+1 < len(tokens) {
					names = append(names, baseName(tokens[i+1]))
					pathTargets = append(pathTargets, tokens[i+1])
				}
				break
			}
			if strings.HasPrefix(tok, "-") {
				if !strings.Contains(tok, "=") && interpValueFlags[tok] {
					skipNext = true
				}
				continue
			}
			names = append(names, baseName(tok))
			pathTargets = append(pathTargets, tok)
			break
		}
	}
	for i := range Known {
		a := &Known[i]
		if a.Not != nil && a.Not.MatchString(args) {
			continue
		}
		for _, n := range names {
			for _, b := range a.Bins {
				if n == b {
					cp := *a
					return &cp
				}
			}
		}
		for _, re := range a.Paths {
			matched := false
			for _, pt := range pathTargets {
				if re.MatchString(pt) {
					matched = true
					break
				}
			}
			// Preserve `-m aider` style interpreter-flag path matches when running an interpreter.
			if !matched && interpRe.MatchString(cmdName) && re.MatchString(args) {
				matched = true
			}
			if matched {
				cp := *a
				return &cp
			}
		}
	}
	return nil
}

// Proc holds a process's parent PID and command line.
type Proc struct {
	PPID int
	Args string
}

// Table is a snapshot of running processes for fast tree lookups.
type Table struct {
	Procs map[int]Proc
	Kids  map[int][]int
}

func psBin() string {
	for _, p := range []string{"/bin/ps", "/usr/bin/ps"} {
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return "ps"
}

// ProcessTable reads the current process tree in one `ps` call.
func ProcessTable(ctx context.Context) *Table {
	t := &Table{Procs: map[int]Proc{}, Kids: map[int][]int{}}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, psBin(), "-awwxo", "pid=,ppid=,args=").Output()
	if err != nil {
		return t
	}
	for _, line := range strings.Split(string(out), "\n") {
		m := psLineRe.FindStringSubmatch(line)
		if len(m) != 4 {
			continue
		}
		pid, _ := strconv.Atoi(m[1])
		ppid, _ := strconv.Atoi(m[2])
		t.Procs[pid] = Proc{PPID: ppid, Args: m[3]}
		t.Kids[ppid] = append(t.Kids[ppid], pid)
	}
	return t
}

// ForPID walks breadth-first from rootPID and returns the nearest coding agent.
func ForPID(t *Table, rootPID int) *Agent {
	if t == nil || rootPID <= 0 {
		return nil
	}
	seen := map[int]bool{}
	q := []int{rootPID}
	for len(q) > 0 && len(seen) <= 200 {
		pid := q[0]
		q = q[1:]
		if seen[pid] {
			continue
		}
		seen[pid] = true
		if p, ok := t.Procs[pid]; ok {
			if a := Match(p.Args); a != nil {
				return a
			}
		}
		q = append(q, t.Kids[pid]...)
	}
	return nil
}
