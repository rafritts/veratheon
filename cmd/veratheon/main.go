// Command veratheon is the single-binary Veratheon terminal multiplexer,
// local SQLite workspace engine, in-process Tailscale node, and unified MCP server.
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/app"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/unified"
	"github.com/rafritts/veratheon-tyrant/internal/mux/hostcfg"
)

var (
	buildVersion     = "dev"
	buildGit         = ""
	buildDate        = ""
	buildCommittedAt = ""
)

func main() {
	if len(os.Args) < 2 {
		printUsage()
		return
	}
	cmd := os.Args[1]
	args := os.Args[2:]
	var err error
	switch cmd {
	case "serve":
		err = cmdServe(args)
	case "start":
		err = cmdStart(args)
	case "stop":
		err = cmdStop(args)
	case "restart":
		err = cmdRestart(args)
	case "status":
		err = cmdStatus(args)
	case "logs":
		err = cmdLogs(args)
	case "connect":
		err = cmdConnect(args)
	case "disconnect":
		err = cmdDisconnect(args)
	case "login":
		err = cmdLogin(args)
	case "logout":
		err = cmdLogout(args)
	case "mcp":
		err = cmdMCP(args)
	case "workspace", "ws":
		err = cmdWorkspace(args)
	case "tray":
		err = cmdTray(args)
	case "version", "-v", "--version":
		fmt.Printf("veratheon %s", buildVersion)
		if buildGit != "" {
			fmt.Printf(" (%s)", buildGit)
		}
		fmt.Println()
	case "help", "-h", "--help":
		printUsage()
	default:
		fmt.Fprintf(os.Stderr, "Unknown command %q.\n\n", cmd)
		printUsage()
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "veratheon %s: %v\n", cmd, err)
		os.Exit(1)
	}
}

func printUsage() {
	fmt.Print(`Veratheon — self-hosted terminal multiplexer, local workspace engine & unified MCP server

Usage:
  veratheon serve [--port 8372]     Run the server in the foreground
  veratheon start                   Start the background server (launchd / systemd / daemon)
  veratheon stop                    Stop the background server
  veratheon restart                 Restart the background server
  veratheon status                  Show server status, reachability, and local workspaces
  veratheon logs [-f] [-n 100]      Show recent server logs
  veratheon connect [--hostname H]  Connect built-in Tailscale for remote access
  veratheon disconnect              Disconnect built-in Tailscale
  veratheon login                   Link this host to Veratheon Cloud (app.veratheon.com)
  veratheon logout                  Unlink this host from Veratheon Cloud
  veratheon mcp                     Run the unified MCP server over stdio
  veratheon workspace <cmd>         Manage local SQLite workspaces (init, list, attach, export)
  veratheon tray [on|off|status]    Show Veratheon in the macOS menu bar / Linux tray
  veratheon version                 Print version info
`)
}

func cmdServe(args []string) error {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	defaultPort := envInt("VERATHEON_PORT", 8372)
	port := fs.Int("port", defaultPort, "Loopback TCP port to listen on (0 for ephemeral)")
	peerPort := fs.Int("peer-port", envIntAny("PEER_PORT", 8372), "Port peers publish on")
	configDir := fs.String("config-dir", hostcfg.DefaultConfigDir(), "Config and data directory")
	tmuxSocket := fs.String("tmux-socket", envStrAny("TMUX_SOCKET"), "Private tmux server socket (-L)")
	tag := fs.String("tag", envStrAny("TAG"), "Session ownership tag (default: main)")
	noTailnet := fs.Bool("no-tailnet", false, "Disable built-in Tailscale even if enabled in tailnet.json")
	if err := fs.Parse(args); err != nil {
		return err
	}

	var extraHosts []string
	if raw := envStrAny("HOSTS"); raw != "" {
		for _, h := range strings.Split(raw, ",") {
			if s := strings.TrimSpace(h); s != "" {
				extraHosts = append(extraHosts, s)
			}
		}
	}
	fixedRaw, hasFixed := lookupEnvAny("PEERS_FIXED")
	var fixedPeers []string
	if hasFixed && fixedRaw != "" {
		for _, p := range strings.Split(fixedRaw, ",") {
			if s := strings.TrimSpace(p); s != "" {
				fixedPeers = append(fixedPeers, s)
			}
		}
	}

	srv, err := app.New(app.Config{
		ConfigDir:      *configDir,
		Port:           *port,
		PeerPort:       *peerPort,
		TmuxSocket:     *tmuxSocket,
		Tag:            *tag,
		ExtraHosts:     extraHosts,
		FixedPeers:     fixedPeers,
		HasFixed:       hasFixed,
		SelfOrigin:     envStrAny("SELF_ORIGIN"),
		PushAllowHTTP:  envStrAny("PUSH_ALLOW_HTTP") != "",
		PushContact:    envStrAny("PUSH_CONTACT"),
		DisableTailnet: *noTailnet,
		Build: app.BuildInfo{
			ID:          buildVersion,
			Git:         buildGit,
			BuiltAt:     buildDate,
			CommittedAt: parseUnixMS(buildCommittedAt),
		},
		Logf: log.Printf,
	})
	if err != nil {
		return err
	}

	// Write agent credential after port is known (for ephemeral port=0, update once bound).
	tok, err := unified.WriteAgentFile(*configDir, *port)
	if err != nil {
		log.Printf("veratheon: warning: could not write agent.json: %v", err)
	}
	mcpSrv := unified.New(unified.Config{
		App:       srv,
		HostToken: tok,
		Version:   buildVersion,
	})
	srv.SetMCPHandler(mcpSrv)

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	// If ephemeral port=0 was requested, update agent.json once bound.
	if *port == 0 {
		go func() {
			for i := 0; i < 100; i++ {
				if p := srv.Port(); p > 0 {
					_ = hostcfg.WriteJSON(*configDir, "agent.json", unified.AgentCred{Port: p, Token: tok})
					return
				}
				time.Sleep(20 * time.Millisecond)
			}
		}()
	}

	return srv.ListenAndServe(ctx)
}

func cmdMCP(args []string) error {
	fs := flag.NewFlagSet("mcp", flag.ContinueOnError)
	configDir := fs.String("config-dir", hostcfg.DefaultConfigDir(), "Config directory containing agent.json")
	if err := fs.Parse(args); err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	return unified.RunStdio(ctx, unified.StdioOptions{ConfigDir: *configDir})
}

func envStrAny(suffix string) string {
	if v := os.Getenv("VERATHEON_" + suffix); v != "" {
		return v
	}
	return os.Getenv("TYRANT_" + suffix)
}

func lookupEnvAny(suffix string) (string, bool) {
	if v, ok := os.LookupEnv("VERATHEON_" + suffix); ok {
		return v, true
	}
	return os.LookupEnv("TYRANT_" + suffix)
}

func envInt(key string, def int) int {
	if n, err := strconv.Atoi(strings.TrimSpace(os.Getenv(key))); err == nil && n >= 0 {
		return n
	}
	return def
}

func envIntAny(suffix string, def int) int {
	if n, err := strconv.Atoi(strings.TrimSpace(envStrAny(suffix))); err == nil && n >= 0 {
		return n
	}
	return def
}

func parseUnixMS(raw string) int64 {
	sec, err := strconv.ParseInt(strings.TrimSpace(raw), 10, 64)
	if err != nil || sec <= 0 {
		return 0
	}
	if sec < 1e12 {
		return sec * 1000
	}
	return sec
}
