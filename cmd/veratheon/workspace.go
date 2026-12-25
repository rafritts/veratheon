package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/rafritts/veratheon/internal/localws"
	"github.com/rafritts/veratheon/internal/mux/hostcfg"
)

func cmdWorkspace(args []string) error {
	if len(args) == 0 {
		printWorkspaceUsage()
		return nil
	}
	sub := args[0]
	rest := args[1:]
	switch sub {
	case "init":
		return cmdWSInit(rest)
	case "list", "ls":
		return cmdWSList(rest)
	case "attach":
		return cmdWSAttach(rest)
	case "export":
		return cmdWSExport(rest)
	case "help", "-h", "--help":
		printWorkspaceUsage()
		return nil
	default:
		return fmt.Errorf("unknown workspace subcommand %q (expected init, list, attach, export)", sub)
	}
}

func printWorkspaceUsage() {
	fmt.Print(`Manage local Veratheon SQLite workspaces under ~/.veratheon/

Usage:
  veratheon workspace init <slug> [name]    Create a new local workspace
  veratheon workspace list                  List local workspaces
  veratheon workspace attach <slug>         Print shell export for attaching a workspace to MCP
  veratheon workspace export <slug> <file>  Export a workspace's single SQLite file
`)
}

func cmdWSInit(args []string) error {
	fs := flag.NewFlagSet("workspace init", flag.ContinueOnError)
	configDir := fs.String("config-dir", hostcfg.DefaultConfigDir(), "Config directory")
	if err := fs.Parse(args); err != nil {
		return err
	}
	pos := fs.Args()
	if len(pos) < 1 {
		return fmt.Errorf("usage: veratheon workspace init <slug> [name]")
	}
	slug := strings.TrimSpace(pos[0])
	name := slug
	if len(pos) > 1 {
		name = strings.Join(pos[1:], " ")
	}
	eng, err := localws.Open(*configDir)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	defer eng.Close(ctx)

	meta, err := eng.Init(ctx, slug, name)
	if err != nil {
		return err
	}
	fmt.Printf("Initialized workspace %q (%s)\n", meta.Slug, meta.ID)
	fmt.Printf("Attach in any terminal session:\n  export VERATHEON_WORKSPACE=%s\n", meta.Slug)
	return nil
}

func cmdWSList(args []string) error {
	fs := flag.NewFlagSet("workspace list", flag.ContinueOnError)
	configDir := fs.String("config-dir", hostcfg.DefaultConfigDir(), "Config directory")
	if err := fs.Parse(args); err != nil {
		return err
	}
	eng, err := localws.Open(*configDir)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	defer eng.Close(ctx)

	list, err := eng.List()
	if err != nil {
		return err
	}
	if len(list) == 0 {
		fmt.Println("No local workspaces yet. Create one with: veratheon workspace init <slug>")
		return nil
	}
	for _, m := range list {
		fmt.Printf("%-24s  %s  (%s)\n", m.Slug, m.Name, m.ID)
	}
	return nil
}

func cmdWSAttach(args []string) error {
	fs := flag.NewFlagSet("workspace attach", flag.ContinueOnError)
	configDir := fs.String("config-dir", hostcfg.DefaultConfigDir(), "Config directory")
	if err := fs.Parse(args); err != nil {
		return err
	}
	pos := fs.Args()
	if len(pos) < 1 {
		return fmt.Errorf("usage: veratheon workspace attach <slug>")
	}
	eng, err := localws.Open(*configDir)
	if err != nil {
		return err
	}
	defer eng.Close(context.Background())
	meta, ok, err := eng.Lookup(pos[0])
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("no workspace %q (run: veratheon workspace list)", pos[0])
	}
	fmt.Printf("export VERATHEON_WORKSPACE='%s'\n", strings.ReplaceAll(meta.Slug, "'", `'\''`))
	if os.Getenv("TMUX") != "" {
		fmt.Fprintf(os.Stderr, "# Or apply to your current tmux session:\n#   tmux set-environment VERATHEON_WORKSPACE '%s'\n", strings.ReplaceAll(meta.Slug, "'", `'\''`))
	}
	return nil
}

func cmdWSExport(args []string) error {
	fs := flag.NewFlagSet("workspace export", flag.ContinueOnError)
	configDir := fs.String("config-dir", hostcfg.DefaultConfigDir(), "Config directory")
	if err := fs.Parse(args); err != nil {
		return err
	}
	pos := fs.Args()
	if len(pos) < 2 {
		return fmt.Errorf("usage: veratheon workspace export <slug> <dest.sqlite>")
	}
	eng, err := localws.Open(*configDir)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	defer eng.Close(ctx)

	if err := eng.Export(ctx, pos[0], pos[1]); err != nil {
		return err
	}
	fmt.Printf("Exported workspace %q to %s\n", pos[0], pos[1])
	return nil
}
