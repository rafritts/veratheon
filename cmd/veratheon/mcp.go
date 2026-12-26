package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/rafritts/veratheon/internal/mcp/unified"
	"github.com/rafritts/veratheon/internal/mux/hostcfg"
)

type mcpClientSpec struct {
	ID         string
	Name       string
	Format     string // "json" or "toml"
	IncludeStd bool   // write "type": "stdio" (Claude Code convention)
	BinNames   []string
	ConfigPath func(home string) string
	DetectDirs func(home string) []string
}

var mcpClients = []mcpClientSpec{
	{
		ID:       "antigravity",
		Name:     "Antigravity CLI",
		Format:   "json",
		BinNames: []string{"agy", "antigravity"},
		ConfigPath: func(home string) string {
			return filepath.Join(home, ".gemini", "config", "mcp_config.json")
		},
		DetectDirs: func(home string) []string {
			return []string{
				filepath.Join(home, ".gemini", "antigravity-cli"),
				filepath.Join(home, ".gemini", "config"),
			}
		},
	},
	{
		ID:         "claude",
		Name:       "Claude Code",
		Format:     "json",
		IncludeStd: true,
		BinNames:   []string{"claude"},
		ConfigPath: func(home string) string {
			return filepath.Join(home, ".claude.json")
		},
		DetectDirs: func(home string) []string {
			return []string{
				filepath.Join(home, ".claude"),
				filepath.Join(home, ".claude.json"),
			}
		},
	},
	{
		ID:       "codex",
		Name:     "Codex CLI",
		Format:   "toml",
		BinNames: []string{"codex"},
		ConfigPath: func(home string) string {
			return filepath.Join(home, ".codex", "config.toml")
		},
		DetectDirs: func(home string) []string {
			return []string{filepath.Join(home, ".codex")}
		},
	},
	{
		ID:       "gemini",
		Name:     "Gemini CLI",
		Format:   "json",
		BinNames: []string{"gemini"},
		ConfigPath: func(home string) string {
			return filepath.Join(home, ".gemini", "settings.json")
		},
		DetectDirs: func(home string) []string {
			return []string{filepath.Join(home, ".gemini", "settings.json")}
		},
	},
}

func cmdMCP(args []string) error {
	if len(args) > 0 {
		switch args[0] {
		case "setup", "install":
			return cmdMCPSetup(args[1:])
		case "status":
			return cmdMCPStatus(args[1:])
		case "remove", "uninstall":
			return cmdMCPRemove(args[1:])
		case "help", "-h", "--help":
			printMCPHelp()
			return nil
		}
	}
	fs := flag.NewFlagSet("mcp", flag.ContinueOnError)
	configDir := fs.String("config-dir", hostcfg.DefaultConfigDir(), "Config directory containing agent.json")
	forceStdio := fs.Bool("stdio", false, "Run the stdio MCP bridge even if stdin is a terminal")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if !*forceStdio && isInteractiveTTY(os.Stdin) {
		printMCPInteractiveHint(resolveVeratheonBin())
		return nil
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	return unified.RunStdio(ctx, unified.StdioOptions{ConfigDir: *configDir})
}

func printMCPHelp() {
	fmt.Print(`Usage:
  veratheon mcp setup [client ...]    Register Veratheon MCP in installed coding agents
  veratheon mcp status                Show which coding agents have Veratheon configured
  veratheon mcp remove [client ...]   Remove Veratheon MCP from coding agent configs
  veratheon mcp [--config-dir DIR]    Run the stdio MCP bridge (launched by coding agents)

Supported clients: antigravity, claude, codex, gemini
`)
}

func printMCPInteractiveHint(bin string) {
	fmt.Printf(`veratheon mcp is the stdio MCP bridge launched automatically by coding agents.

To connect your installed agents on this machine, run:
  veratheon mcp setup

To check or remove registrations:
  veratheon mcp status
  veratheon mcp remove

Or add manually to any MCP client config (no repo clone needed):
  {
    "mcpServers": {
      "veratheon": {
        "command": %q,
        "args": ["mcp"]
      }
    }
  }
`, bin)
}

func cmdMCPSetup(args []string) error {
	fs := flag.NewFlagSet("mcp setup", flag.ContinueOnError)
	configDir := fs.String("config-dir", "", "Optional custom Veratheon config directory")
	if err := fs.Parse(args); err != nil {
		return err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	bin := resolveVeratheonBin()
	mcpArgs := []string{"mcp"}
	if dir := strings.TrimSpace(*configDir); dir != "" {
		mcpArgs = append(mcpArgs, "--config-dir", dir)
	}
	targets, explicit, err := selectMCPClients(home, fs.Args())
	if err != nil {
		return err
	}
	if len(targets) == 0 {
		fmt.Println("No supported coding agent CLIs detected (antigravity, claude, codex, gemini).")
		fmt.Println("Pass a client name explicitly, e.g.: veratheon mcp setup antigravity")
		return nil
	}
	var changedAny bool
	for _, c := range targets {
		path := c.ConfigPath(home)
		changed, err := configureMCPClient(c, path, bin, mcpArgs)
		if err != nil {
			if explicit {
				return fmt.Errorf("%s (%s): %w", c.ID, path, err)
			}
			fmt.Fprintf(os.Stderr, "  ! %-16s %s: %v\n", c.Name, path, err)
			continue
		}
		if changed {
			changedAny = true
			fmt.Printf("  ✓ %-16s configured (%s)\n", c.Name, path)
		} else {
			fmt.Printf("  · %-16s already configured (%s)\n", c.Name, path)
		}
	}
	if changedAny {
		fmt.Println("\nStart a new agent session to pick up Veratheon's 7 MCP tools (enter, terminal, show, device, notify, ask, feedback).")
	}
	return nil
}

func cmdMCPStatus(args []string) error {
	fs := flag.NewFlagSet("mcp status", flag.ContinueOnError)
	if err := fs.Parse(args); err != nil {
		return err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	fmt.Printf("Binary: %s\n\n", resolveVeratheonBin())
	for _, c := range mcpClients {
		path := c.ConfigPath(home)
		detected := detectMCPClient(home, c)
		cmd, ok := readMCPClientCommand(c, path)
		state := "not detected"
		switch {
		case ok:
			state = "configured -> " + cmd
		case detected:
			state = "detected, not configured"
		}
		fmt.Printf("  %-16s %-34s %s\n", c.Name, state, path)
	}
	return nil
}

func cmdMCPRemove(args []string) error {
	fs := flag.NewFlagSet("mcp remove", flag.ContinueOnError)
	if err := fs.Parse(args); err != nil {
		return err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	targets, explicit, err := selectMCPClientsForRemove(home, fs.Args())
	if err != nil {
		return err
	}
	if len(targets) == 0 {
		fmt.Println("Veratheon MCP is not configured in any detected client.")
		return nil
	}
	for _, c := range targets {
		path := c.ConfigPath(home)
		removed, err := removeMCPClient(c, path)
		if err != nil {
			if explicit {
				return fmt.Errorf("%s (%s): %w", c.ID, path, err)
			}
			fmt.Fprintf(os.Stderr, "  ! %-16s %s: %v\n", c.Name, path, err)
			continue
		}
		if removed {
			fmt.Printf("  ✓ %-16s removed (%s)\n", c.Name, path)
		} else {
			fmt.Printf("  · %-16s not configured (%s)\n", c.Name, path)
		}
	}
	return nil
}

func selectMCPClients(home string, names []string) ([]mcpClientSpec, bool, error) {
	if len(names) > 0 {
		list, err := lookupMCPClients(names)
		return list, true, err
	}
	var out []mcpClientSpec
	for _, c := range mcpClients {
		if detectMCPClient(home, c) {
			out = append(out, c)
		}
	}
	return out, false, nil
}

func selectMCPClientsForRemove(home string, names []string) ([]mcpClientSpec, bool, error) {
	if len(names) > 0 {
		list, err := lookupMCPClients(names)
		return list, true, err
	}
	var out []mcpClientSpec
	for _, c := range mcpClients {
		if _, ok := readMCPClientCommand(c, c.ConfigPath(home)); ok {
			out = append(out, c)
		}
	}
	return out, false, nil
}

func lookupMCPClients(names []string) ([]mcpClientSpec, error) {
	var out []mcpClientSpec
	seen := map[string]bool{}
	for _, raw := range names {
		key := strings.ToLower(strings.TrimSpace(raw))
		switch key {
		case "agy":
			key = "antigravity"
		case "claude-code":
			key = "claude"
		case "gemini-cli":
			key = "gemini"
		}
		if key == "all" {
			return append([]mcpClientSpec(nil), mcpClients...), nil
		}
		found := false
		for _, c := range mcpClients {
			if c.ID == key {
				if !seen[c.ID] {
					seen[c.ID] = true
					out = append(out, c)
				}
				found = true
				break
			}
		}
		if !found {
			return nil, fmt.Errorf("unknown client %q (supported: antigravity, claude, codex, gemini)", raw)
		}
	}
	return out, nil
}

func detectMCPClient(home string, c mcpClientSpec) bool {
	for _, bin := range c.BinNames {
		if _, err := exec.LookPath(bin); err == nil {
			return true
		}
	}
	for _, p := range c.DetectDirs(home) {
		if _, err := os.Stat(p); err == nil {
			return true
		}
	}
	return false
}

func resolveVeratheonBin() string {
	exe, _ := os.Executable()
	var exeInfo os.FileInfo
	if exe != "" {
		exeInfo, _ = os.Stat(exe)
	}
	// Prefer a stable PATH / ~/.local/bin install path over a symlink target
	// (e.g. Homebrew Cellar version paths or a repo bin/ symlink target).
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		cand := filepath.Join(home, ".local", "bin", "veratheon")
		if st, err := os.Stat(cand); err == nil && !st.IsDir() && st.Mode()&0o111 != 0 {
			if exeInfo == nil || os.SameFile(exeInfo, st) || strings.Contains(exe, "go-build") || strings.HasPrefix(exe, os.TempDir()) {
				return cand
			}
		}
	}
	if p, err := exec.LookPath("veratheon"); err == nil {
		if abs, aerr := filepath.Abs(p); aerr == nil {
			p = abs
		}
		if st, err := os.Stat(p); err == nil && (exeInfo == nil || os.SameFile(exeInfo, st)) {
			return p
		}
	}
	if exe != "" && !strings.Contains(exe, "go-build") && !strings.HasPrefix(exe, os.TempDir()) {
		return exe
	}
	return "veratheon"
}

func isInteractiveTTY(f *os.File) bool {
	if f == nil {
		return false
	}
	st, err := f.Stat()
	if err != nil {
		return false
	}
	return st.Mode()&os.ModeCharDevice != 0
}
