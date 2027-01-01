// Command veratheon is the single-binary Veratheon terminal multiplexer
// and MCP server.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"sync"
	"syscall"

	"github.com/rafritts/veratheon/internal/app"
	"github.com/rafritts/veratheon/internal/mcp/unified"
	"github.com/rafritts/veratheon/internal/mux/hostcfg"
	"github.com/rafritts/veratheon/internal/mux/peers"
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
	case "link":
		err = cmdLink(args)
	case "unlink":
		err = cmdUnlink(args)
	case "mcp":
		err = cmdMCP(args)
	case "update":
		err = cmdUpdate(args)
	case "tray":
		err = cmdTray(args)
	case "uninstall":
		err = cmdUninstall(args)
	case "version", "-v", "--version":
		fmt.Printf("veratheon %s\n", fullBuildID())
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
	fmt.Print(`Veratheon — self-hosted terminal multiplexer & MCP server

Usage:
  veratheon serve [--port 8372]     Run the server in the foreground
  veratheon start                   Start the background server (launchd / systemd / daemon)
  veratheon stop                    Stop the background server
  veratheon restart                 Restart the background server
  veratheon status                  Show server status and reachability
  veratheon logs [-f] [-n 100]      Show recent server logs
  veratheon link                    Link this machine to your veratheon.com account
  veratheon unlink                  Unlink this machine from veratheon.com
  veratheon mcp setup [clients...]  Register Veratheon MCP in Antigravity / Claude / Codex / Gemini
  veratheon mcp [status|remove]     Inspect or remove MCP registrations (or run stdio bridge)
  veratheon update [--check]        Update Veratheon to the latest verified release and restart
  veratheon tray [on|off|status]    Show Veratheon in the macOS menu bar / Linux tray
  veratheon uninstall [--purge]     Stop services, clean up Tailscale Serve, and uninstall
  veratheon version                 Print version info
`)
}

func cmdServe(args []string) error {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	defListen, defServe := defaultPorts()
	port := fs.Int("port", defListen, "Loopback TCP port to listen on (0 for ephemeral)")
	peerPort := fs.Int("peer-port", defServe, "Port peers publish on")
	configDir := fs.String("config-dir", hostcfg.DefaultConfigDir(), "Config and data directory")
	tmuxSocket := fs.String("tmux-socket", os.Getenv("VERATHEON_TMUX_SOCKET"), "Private tmux server socket (-L)")
	tag := fs.String("tag", os.Getenv("VERATHEON_TAG"), "Session ownership tag (default: main)")
	if err := fs.Parse(args); err != nil {
		return err
	}

	var extraHosts []string
	if raw := os.Getenv("VERATHEON_HOSTS"); raw != "" {
		for _, h := range strings.Split(raw, ",") {
			if s := strings.TrimSpace(h); s != "" {
				extraHosts = append(extraHosts, s)
			}
		}
	}
	fixedRaw, hasFixed := os.LookupEnv("VERATHEON_PEERS_FIXED")
	var fixedPeers []string
	if hasFixed && fixedRaw != "" {
		for _, p := range strings.Split(fixedRaw, ",") {
			if s := strings.TrimSpace(p); s != "" {
				fixedPeers = append(fixedPeers, s)
			}
		}
	}

	lockF, err := acquireServerLock(*configDir)
	if err != nil {
		return err
	}
	var releaseOnce sync.Once
	releaseLock := func() {
		releaseOnce.Do(func() {
			_ = syscall.Flock(int(lockF.Fd()), syscall.LOCK_UN)
			_ = lockF.Close()
		})
	}
	defer releaseLock()

	servePort := resolveServePort(*port, *peerPort)
	srv, err := app.New(app.Config{
		ConfigDir:     *configDir,
		Port:          *port,
		ServePort:     servePort,
		PeerPort:      *peerPort,
		TmuxSocket:    *tmuxSocket,
		Tag:           *tag,
		ExtraHosts:    extraHosts,
		FixedPeers:    fixedPeers,
		HasFixed:      hasFixed,
		SelfOrigin:    os.Getenv("VERATHEON_SELF_ORIGIN"),
		PushAllowHTTP: os.Getenv("VERATHEON_PUSH_ALLOW_HTTP") != "",
		PushContact:   os.Getenv("VERATHEON_PUSH_CONTACT"),
		Build: app.BuildInfo{
			ID:          fullBuildID(),
			Version:     buildVersion,
			Git:         buildGit,
			BuiltAt:     buildDate,
			CommittedAt: parseUnixMS(buildCommittedAt),
		},
		Logf: log.Printf,
	})
	if err != nil {
		return err
	}

	tok, err := unified.GenerateHostToken()
	if err != nil || tok == "" {
		return fmt.Errorf("could not generate host token: %w", err)
	}
	mcpSrv := unified.New(unified.Config{
		App:       srv,
		HostToken: tok,
		Version:   buildVersion,
	})
	srv.SetMCPHandler(mcpSrv)
	// Write agent.json only once the port is bound and Tailscale preflight passed,
	// so a failed or duplicate invocation never clobbers a live server's token.
	srv.SetOnListening(func(boundPort int) {
		if werr := unified.SaveAgentFile(*configDir, boundPort, tok); werr != nil {
			log.Printf("warning: could not write agent.json: %v", werr)
		}
	})

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	err = srv.ListenAndServe(ctx)
	releaseLock()
	var restartReq *app.RestartRequestedError
	if errors.As(err, &restartReq) {
		if restartReq.Launchd {
			return nil
		}
		argv := append([]string(nil), os.Args...)
		if len(argv) == 0 {
			argv = []string{restartReq.TargetBin, "serve"}
		} else {
			argv[0] = restartReq.TargetBin
		}
		return syscall.Exec(restartReq.TargetBin, argv, os.Environ())
	}
	return err
}

func fullBuildID() string {
	v := strings.TrimSpace(buildVersion)
	g := strings.TrimSpace(buildGit)
	if v == "" {
		if g != "" {
			return g
		}
		return "dev"
	}
	if g != "" && g != v && !strings.Contains(v, "+"+g) {
		return v + "+" + g
	}
	return v
}

func defaultPorts() (listenPort, servePort int) {
	servePort = envInt("VERATHEON_PEER_PORT", 8372)
	if strings.TrimSpace(os.Getenv("VERATHEON_PORT")) != "" {
		listenPort = envInt("VERATHEON_PORT", 8372)
		if strings.TrimSpace(os.Getenv("VERATHEON_PEER_PORT")) == "" && !peers.IsWindowsTailscale(peers.FindTailscale()) {
			servePort = listenPort
		}
		return listenPort, servePort
	}
	listenPort = peers.DefaultListenPort(peers.FindTailscale(), servePort)
	return listenPort, servePort
}

func resolveServePort(listenPort, peerPort int) int {
	if peers.IsWindowsTailscale(peers.FindTailscale()) && peerPort > 0 {
		return peerPort
	}
	return listenPort
}

func envInt(key string, def int) int {
	if n, err := strconv.Atoi(strings.TrimSpace(os.Getenv(key))); err == nil && n >= 0 {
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
