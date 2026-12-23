package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/app"
	"github.com/rafritts/veratheon-tyrant/internal/localws"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/unified"
	"github.com/rafritts/veratheon-tyrant/internal/mux/hostcfg"
	"github.com/rafritts/veratheon-tyrant/internal/tailnet"
)

func pidFile(dir string) string { return filepath.Join(dir, "server.pid") }
func logFile(dir string) string { return filepath.Join(dir, "server.log") }

func readPID(dir string) int {
	b, err := os.ReadFile(pidFile(dir))
	if err != nil {
		return 0
	}
	n, _ := strconv.Atoi(strings.TrimSpace(string(b)))
	return n
}

func pidAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	return syscall.Kill(pid, 0) == nil
}

func cmdStart(args []string) error {
	fs := flag.NewFlagSet("start", flag.ContinueOnError)
	port := fs.Int("port", envInt("VERATHEON_PORT", 8372), "Loopback port")
	configDir := fs.String("config-dir", hostcfg.DefaultConfigDir(), "Config directory")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if err := os.MkdirAll(*configDir, 0o700); err != nil {
		return err
	}
	if pid := readPID(*configDir); pidAlive(pid) {
		fmt.Printf("Veratheon is already running (pid %d).\n", pid)
		return nil
	}
	if probeRunning(*port) {
		fmt.Printf("Veratheon is already listening on http://127.0.0.1:%d.\n", *port)
		return nil
	}

	// Prefer launchd/systemd if installed as a user service.
	if runtime.GOOS == "darwin" {
		plist := launchdPlistPath()
		if _, err := os.Stat(plist); err == nil {
			_ = exec.Command("launchctl", "load", "-w", plist).Run()
			fmt.Println("Started Veratheon via launchd.")
			return waitReady(*port, 0)
		}
	}
	if runtime.GOOS == "linux" {
		unit := systemdUnitPath()
		if _, err := os.Stat(unit); err == nil {
			_ = exec.Command("systemctl", "--user", "start", "veratheon.service").Run()
			fmt.Println("Started Veratheon via systemd.")
			return waitReady(*port, 0)
		}
	}

	exe, err := os.Executable()
	if err != nil {
		return err
	}
	lf, err := os.OpenFile(logFile(*configDir), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	cmd := exec.Command(exe, "serve", "--port", strconv.Itoa(*port), "--config-dir", *configDir)
	cmd.Stdout = lf
	cmd.Stderr = lf
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		_ = lf.Close()
		return err
	}
	_ = lf.Close()
	_ = os.WriteFile(pidFile(*configDir), []byte(strconv.Itoa(cmd.Process.Pid)+"\n"), 0o600)
	if err := waitReady(*port, cmd.Process.Pid); err != nil {
		_ = os.Remove(pidFile(*configDir))
		return err
	}
	fmt.Printf("Started Veratheon (pid %d) on http://127.0.0.1:%d\n", cmd.Process.Pid, *port)
	return nil
}

func probeRunning(port int) bool {
	if port <= 0 {
		return false
	}
	client := &http.Client{Timeout: 400 * time.Millisecond}
	resp, err := client.Get(fmt.Sprintf("http://127.0.0.1:%d/api/build", port))
	if err != nil {
		return false
	}
	_ = resp.Body.Close()
	return resp.StatusCode == http.StatusOK
}

func waitReady(port, pid int) error {
	url := fmt.Sprintf("http://127.0.0.1:%d/api/build", port)
	client := &http.Client{Timeout: 500 * time.Millisecond}
	for i := 0; i < 30; i++ {
		if pid > 0 && !pidAlive(pid) {
			return fmt.Errorf("server exited immediately (see veratheon logs)")
		}
		if resp, err := client.Get(url); err == nil {
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return nil
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	return fmt.Errorf("server did not become ready on 127.0.0.1:%d (see veratheon logs)", port)
}

func cmdStop(args []string) error {
	fs := flag.NewFlagSet("stop", flag.ContinueOnError)
	configDir := fs.String("config-dir", hostcfg.DefaultConfigDir(), "Config directory")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if runtime.GOOS == "darwin" {
		plist := launchdPlistPath()
		if _, err := os.Stat(plist); err == nil {
			_ = exec.Command("launchctl", "unload", plist).Run()
		}
	}
	if runtime.GOOS == "linux" {
		unit := systemdUnitPath()
		if _, err := os.Stat(unit); err == nil {
			_ = exec.Command("systemctl", "--user", "stop", "veratheon.service").Run()
		}
	}
	pid := readPID(*configDir)
	if !pidAlive(pid) {
		_ = os.Remove(pidFile(*configDir))
		fmt.Println("Veratheon is not running.")
		return nil
	}
	_ = syscall.Kill(pid, syscall.SIGTERM)
	for i := 0; i < 30; i++ {
		if !pidAlive(pid) {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	_ = os.Remove(pidFile(*configDir))
	fmt.Printf("Stopped Veratheon (pid %d).\n", pid)
	return nil
}

func cmdRestart(args []string) error {
	fs := flag.NewFlagSet("restart", flag.ContinueOnError)
	port := fs.Int("port", envInt("VERATHEON_PORT", 8372), "Loopback port")
	configDir := fs.String("config-dir", hostcfg.DefaultConfigDir(), "Config directory")
	if err := fs.Parse(args); err != nil {
		return err
	}
	_ = cmdStop([]string{"--config-dir", *configDir})
	return cmdStart([]string{"--port", strconv.Itoa(*port), "--config-dir", *configDir})
}

func cmdStatus(args []string) error {
	fs := flag.NewFlagSet("status", flag.ContinueOnError)
	configDir := fs.String("config-dir", hostcfg.DefaultConfigDir(), "Config directory")
	if err := fs.Parse(args); err != nil {
		return err
	}
	cred, err := unified.ReadAgentFile(*configDir)
	port := envInt("VERATHEON_PORT", 8372)
	if err == nil && cred.Port > 0 {
		port = cred.Port
	}
	client := &http.Client{Timeout: 2 * time.Second}
	resp, err := client.Get(fmt.Sprintf("http://127.0.0.1:%d/api/host/overview", port))
	if err != nil {
		fmt.Printf("Server:     stopped (port %d)\n", port)
		fmt.Printf("Config dir: %s\n", *configDir)
		printWorkspacesSummary(*configDir)
		printTraySummary()
		return nil
	}
	defer resp.Body.Close()
	var ov map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&ov)
	host, _ := ov["host"].(map[string]any)
	sessList, _ := ov["sessions"].([]any)
	reach, _ := ov["reach"].(map[string]any)
	fmt.Printf("Server:     running on http://127.0.0.1:%d\n", port)
	fmt.Printf("MCP:        http://127.0.0.1:%d/mcp (stdio: veratheon mcp)\n", port)
	if host != nil {
		fmt.Printf("Host:       %v (%v)\n", host["name"], host["id"])
	}
	fmt.Printf("Sessions:   %d\n", len(sessList))
	if reach != nil {
		st, _ := reach["state"].(string)
		addr, _ := reach["address"].(string)
		if addr != "" {
			fmt.Printf("Reach:      %s (%s)\n", st, addr)
		} else {
			fmt.Printf("Reach:      %s\n", st)
		}
	}
	fmt.Printf("Config dir: %s\n", *configDir)
	printCloudSummary(*configDir)
	printWorkspacesSummary(*configDir)
	printTraySummary()
	return nil
}

func printCloudSummary(configDir string) {
	cfg, ok := app.LoadCloudConfig(configDir)
	if !ok {
		fmt.Println("Cloud:      not linked (optional: veratheon login)")
		return
	}
	if cfg.Email != "" {
		fmt.Printf("Cloud:      linked (%s -> %s)\n", cfg.Email, cfg.URL)
	} else {
		fmt.Printf("Cloud:      linked (%s)\n", cfg.URL)
	}
}

func printTraySummary() {
	bin := findTrayBinary()
	if bin == "" {
		return
	}
	out, err := exec.Command(bin, "status").Output()
	if err != nil {
		return
	}
	line := strings.TrimSpace(string(out))
	if line != "" {
		fmt.Printf("Tray:       %s\n", line)
	}
}

func printWorkspacesSummary(configDir string) {
	eng, err := localws.Open(configDir)
	if err != nil {
		return
	}
	defer eng.Close(context.Background())
	list, err := eng.List()
	if err != nil || len(list) == 0 {
		fmt.Println("Workspaces: none (run: veratheon workspace init <slug>)")
		return
	}
	var slugs []string
	for _, m := range list {
		slugs = append(slugs, m.Slug)
	}
	fmt.Printf("Workspaces: %s\n", strings.Join(slugs, ", "))
}

func cmdLogs(args []string) error {
	fs := flag.NewFlagSet("logs", flag.ContinueOnError)
	configDir := fs.String("config-dir", hostcfg.DefaultConfigDir(), "Config directory")
	lines := fs.Int("n", 100, "Number of lines to show")
	follow := fs.Bool("f", false, "Follow log output")
	if err := fs.Parse(args); err != nil {
		return err
	}
	lf := logFile(*configDir)
	if _, err := os.Stat(lf); err != nil {
		fmt.Printf("No log file at %s yet.\n", lf)
		return nil
	}
	tArgs := []string{"-n", strconv.Itoa(*lines)}
	if *follow {
		tArgs = append(tArgs, "-f")
	}
	tArgs = append(tArgs, lf)
	cmd := exec.Command("tail", tArgs...)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	return cmd.Run()
}

func cmdConnect(args []string) error {
	fs := flag.NewFlagSet("connect", flag.ContinueOnError)
	configDir := fs.String("config-dir", hostcfg.DefaultConfigDir(), "Config directory")
	hostname := fs.String("hostname", "", "Tailscale device hostname")
	authKey := fs.String("auth-key", "", "Optional Tailscale auth key (never persisted)")
	port := fs.Int("port", envInt("VERATHEON_PORT", 8372), "Local Veratheon server port")
	if err := fs.Parse(args); err != nil {
		return err
	}
	hn := strings.TrimSpace(*hostname)
	if hn == "" {
		hn = "veratheon-" + strings.ToLower(hostcfg.DefaultName())
	}
	cfg := app.TailnetFileConfig{Enabled: true, Hostname: hn}
	if err := hostcfg.WriteJSON(*configDir, "tailnet.json", cfg); err != nil {
		return err
	}
	fmt.Printf("Enabled built-in Tailscale as %q.\n", hn)
	fmt.Println("Connecting to Tailscale...")
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	node, err := tailnet.Start(ctx, tailnet.Config{
		StateDir:   filepath.Join(*configDir, "tailnet", "state"),
		Hostname:   hn,
		TargetPort: *port,
	})
	if err != nil {
		return err
	}
	defer node.Close()

	if *authKey != "" {
		if err := node.LoginWithKey(ctx, *authKey); err != nil {
			return err
		}
	} else {
		if url, err := node.StartLogin(ctx); err == nil && url != "" {
			fmt.Printf("\nOpen this link to sign in:\n  %s\n\nWaiting for sign-in...\n", url)
		}
	}
	for i := 0; i < 60; i++ {
		st, err := node.Status(ctx)
		if err == nil && st.SignedIn {
			fmt.Printf("Connected! Reachable at %s\n", st.Origin)
			if len(st.Missing) > 0 {
				fmt.Printf("Tailnet settings needed: %s\n", strings.Join(st.Missing, ", "))
			}
			fmt.Println("Restart the server so it serves on this tailnet address: veratheon restart")
			return nil
		}
		if err == nil && st.AuthURL != "" && i == 0 && *authKey == "" {
			fmt.Printf("Sign-in URL: %s\n", st.AuthURL)
		}
		time.Sleep(2 * time.Second)
	}
	fmt.Println("Still waiting for sign-in; check status with: veratheon status")
	return nil
}

func cmdDisconnect(args []string) error {
	fs := flag.NewFlagSet("disconnect", flag.ContinueOnError)
	configDir := fs.String("config-dir", hostcfg.DefaultConfigDir(), "Config directory")
	if err := fs.Parse(args); err != nil {
		return err
	}
	var cfg app.TailnetFileConfig
	_ = hostcfg.ReadJSON(*configDir, "tailnet.json", &cfg)
	cfg.Enabled = false
	if err := hostcfg.WriteJSON(*configDir, "tailnet.json", cfg); err != nil {
		return err
	}
	fmt.Println("Disabled built-in Tailscale. Run `veratheon restart` to apply.")
	return nil
}

func launchdPlistPath() string {
	h, _ := os.UserHomeDir()
	return filepath.Join(h, "Library", "LaunchAgents", "com.veratheon.server.plist")
}

func systemdUnitPath() string {
	h, _ := os.UserHomeDir()
	return filepath.Join(h, ".config", "systemd", "user", "veratheon.service")
}
