package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/rafritts/veratheon/internal/app"
	"github.com/rafritts/veratheon/internal/mcp/unified"
	"github.com/rafritts/veratheon/internal/mux/hostcfg"
	"github.com/rafritts/veratheon/internal/mux/peers"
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
	defListen, defServe := defaultPorts()
	port := fs.Int("port", defListen, "Loopback port")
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
	if err := checkPortFree(*port); err != nil {
		return fmt.Errorf("127.0.0.1:%d is already in use by another process (%w); stop it or pass --port", *port, err)
	}

	servePort := resolveServePort(*port, defServe)
	var tsOrigin string
	if _, hasFixed := os.LookupEnv("VERATHEON_PEERS_FIXED"); !hasFixed {
		origin, _, err := peers.EnsureTailscaleServeProxy(peers.FindTailscale(), servePort, *port, 15*time.Second)
		if err != nil {
			return err
		}
		tsOrigin = origin
		if err := checkPortFree(*port); err != nil {
			return fmt.Errorf("127.0.0.1:%d became occupied after configuring Tailscale Serve (%w); check `tailscale serve status` or pass --port", *port, err)
		}
	}

	logOffset := fileSize(logFile(*configDir))

	// Prefer launchd/systemd only when using default configDir and default listen port.
	defaultDir := hostcfg.DefaultConfigDir()
	if *configDir == defaultDir && *port == defListen {
		if runtime.GOOS == "darwin" {
			plist := launchdPlistPath()
			if _, err := os.Stat(plist); err == nil {
				if err := runQuick(5*time.Second, "launchctl", "load", "-w", plist); err != nil {
					return fmt.Errorf("launchctl load failed: %w", err)
				}
				if err := waitReady(*port, *configDir, logOffset, nil, nil); err != nil {
					return err
				}
				fmt.Printf("Started Veratheon via launchd (%s)\n", tsOrigin)
				return nil
			}
		}
		if runtime.GOOS == "linux" && systemdUserActive() {
			unit := systemdUnitPath()
			if _, err := os.Stat(unit); err == nil {
				_ = runQuick(3*time.Second, "systemctl", "--user", "reset-failed", "veratheon.service")
				if err := runQuick(5*time.Second, "systemctl", "--user", "restart", "veratheon.service"); err != nil {
					return fmt.Errorf("systemctl start failed: %w", err)
				}
				if err := waitReady(*port, *configDir, logOffset, nil, checkSystemdService); err != nil {
					return err
				}
				fmt.Printf("Started Veratheon via systemd (%s)\n", tsOrigin)
				return nil
			}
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
	exited := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(exited)
	}()
	_ = os.WriteFile(pidFile(*configDir), []byte(strconv.Itoa(cmd.Process.Pid)+"\n"), 0o600)
	if err := waitReady(*port, *configDir, logOffset, exited, nil); err != nil {
		_ = syscall.Kill(cmd.Process.Pid, syscall.SIGTERM)
		_ = os.Remove(pidFile(*configDir))
		return err
	}
	if tsOrigin != "" {
		fmt.Printf("Started Veratheon (pid %d) on %s (local: http://127.0.0.1:%d)\n", cmd.Process.Pid, tsOrigin, *port)
	} else {
		fmt.Printf("Started Veratheon (pid %d) on http://127.0.0.1:%d\n", cmd.Process.Pid, *port)
	}
	return nil
}

func runQuick(timeout time.Duration, name string, args ...string) error {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.WaitDelay = time.Second
	return cmd.Run()
}

func systemdUserActive() bool {
	if _, err := os.Stat("/run/systemd/system"); err != nil {
		return false
	}
	return runQuick(2*time.Second, "systemctl", "--user", "show-environment") == nil
}

func checkPortFree(port int) error {
	ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		return err
	}
	_ = ln.Close()
	return nil
}

func checkSystemdService() error {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "systemctl", "--user", "show", "-p", "ActiveState", "-p", "SubState", "-p", "NRestarts", "veratheon.service")
	cmd.WaitDelay = time.Second
	out, err := cmd.Output()
	if err != nil {
		return nil
	}
	var active, sub string
	var restarts int
	for _, line := range strings.Split(string(out), "\n") {
		k, v, ok := strings.Cut(strings.TrimSpace(line), "=")
		if !ok {
			continue
		}
		switch k {
		case "ActiveState":
			active = v
		case "SubState":
			sub = v
		case "NRestarts":
			restarts, _ = strconv.Atoi(v)
		}
	}
	if active == "failed" || restarts > 0 || sub == "auto-restart" {
		return fmt.Errorf("systemd service failed to stay running (state=%s/%s restarts=%d)", active, sub, restarts)
	}
	return nil
}

func fileSize(p string) int64 {
	if fi, err := os.Stat(p); err == nil {
		return fi.Size()
	}
	return 0
}

func recentLogTail(configDir string, since int64) string {
	f, err := os.Open(logFile(configDir))
	if err != nil {
		return ""
	}
	defer f.Close()
	if fi, err := f.Stat(); err == nil && since > 0 && since < fi.Size() {
		_, _ = f.Seek(since, 0)
	}
	buf := make([]byte, 4096)
	n, _ := f.Read(buf)
	if n <= 0 {
		return ""
	}
	var lines []string
	for _, l := range strings.Split(strings.TrimSpace(string(buf[:n])), "\n") {
		if s := strings.TrimSpace(l); s != "" {
			lines = append(lines, s)
		}
	}
	if len(lines) > 4 {
		lines = lines[len(lines)-4:]
	}
	return strings.Join(lines, " | ")
}

func readAgentPort(configDir string) int {
	if cred, err := unified.ReadAgentFile(configDir); err == nil && cred.Port > 0 {
		return cred.Port
	}
	return 0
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

func waitReady(port int, configDir string, logOffset int64, exited <-chan struct{}, checkAlive func() error) error {
	url := fmt.Sprintf("http://127.0.0.1:%d/api/build", port)
	client := &http.Client{Timeout: 400 * time.Millisecond}
	deadline := time.Now().Add(12 * time.Second)
	fail := func(base string) error {
		if tail := recentLogTail(configDir, logOffset); tail != "" {
			return fmt.Errorf("%s: %s", base, tail)
		}
		return fmt.Errorf("%s (see veratheon logs)", base)
	}
	for time.Now().Before(deadline) {
		if exited != nil {
			select {
			case <-exited:
				return fail("server exited immediately")
			default:
			}
		}
		if resp, err := client.Get(url); err == nil {
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return nil
			}
		}
		if checkAlive != nil {
			if err := checkAlive(); err != nil {
				return fail(err.Error())
			}
		}
		time.Sleep(150 * time.Millisecond)
	}
	return fail(fmt.Sprintf("server did not become ready on 127.0.0.1:%d", port))
}

func cmdStop(args []string) error {
	fs := flag.NewFlagSet("stop", flag.ContinueOnError)
	configDir := fs.String("config-dir", hostcfg.DefaultConfigDir(), "Config directory")
	if err := fs.Parse(args); err != nil {
		return err
	}
	stoppedService := false
	if *configDir == hostcfg.DefaultConfigDir() {
		if runtime.GOOS == "darwin" {
			plist := launchdPlistPath()
			if _, err := os.Stat(plist); err == nil {
				if err := runQuick(5*time.Second, "launchctl", "unload", plist); err == nil {
					stoppedService = true
				}
			}
		}
		if runtime.GOOS == "linux" {
			unit := systemdUnitPath()
			if _, err := os.Stat(unit); err == nil {
				if err := runQuick(5*time.Second, "systemctl", "--user", "stop", "veratheon.service"); err == nil {
					stoppedService = true
				}
			}
		}
	}
	pid := readPID(*configDir)
	if !pidAlive(pid) {
		_ = os.Remove(pidFile(*configDir))
		if stoppedService {
			// launchctl unload returns asynchronously while the server finishes Close().
			port := readAgentPort(*configDir)
			if port <= 0 {
				port, _ = defaultPorts()
			}
			for i := 0; i < 40 && probeRunning(port); i++ {
				time.Sleep(100 * time.Millisecond)
			}
			fmt.Println("Stopped Veratheon service.")
			return nil
		}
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
	if pidAlive(pid) {
		return fmt.Errorf("Veratheon (pid %d) did not stop within 3s", pid)
	}
	_ = os.Remove(pidFile(*configDir))
	fmt.Printf("Stopped Veratheon (pid %d).\n", pid)
	return nil
}

func cmdRestart(args []string) error {
	fs := flag.NewFlagSet("restart", flag.ContinueOnError)
	defListen, _ := defaultPorts()
	port := fs.Int("port", defListen, "Loopback port")
	configDir := fs.String("config-dir", hostcfg.DefaultConfigDir(), "Config directory")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if err := cmdStop([]string{"--config-dir", *configDir}); err != nil {
		return err
	}
	return cmdStart([]string{"--port", strconv.Itoa(*port), "--config-dir", *configDir})
}

func cmdStatus(args []string) error {
	fs := flag.NewFlagSet("status", flag.ContinueOnError)
	configDir := fs.String("config-dir", hostcfg.DefaultConfigDir(), "Config directory")
	if err := fs.Parse(args); err != nil {
		return err
	}
	cred, err := unified.ReadAgentFile(*configDir)
	port, _ := defaultPorts()
	if err == nil && cred.Port > 0 {
		port = cred.Port
	}
	client := &http.Client{Timeout: 2 * time.Second}
	resp, err := client.Get(fmt.Sprintf("http://127.0.0.1:%d/api/host/overview", port))
	if err != nil {
		fmt.Printf("Server:     stopped (port %d)\n", port)
		fmt.Printf("Config dir: %s\n", *configDir)
		printCloudSummary(*configDir)
		printTraySummary()
		return nil
	}
	defer resp.Body.Close()
	var ov map[string]any
	if resp.StatusCode != http.StatusOK || json.NewDecoder(resp.Body).Decode(&ov) != nil || ov["host"] == nil {
		fmt.Printf("Server:     stopped (port %d returned HTTP %d)\n", port, resp.StatusCode)
		fmt.Printf("Config dir: %s\n", *configDir)
		printCloudSummary(*configDir)
		printTraySummary()
		return nil
	}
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
	printTraySummary()
	return nil
}

func printCloudSummary(configDir string) {
	cfg, ok := app.LoadCloudConfig(configDir)
	if !ok {
		fmt.Println("Cloud:      not linked (optional: veratheon link)")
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
	tArgs = append(tArgs, "--", lf)
	cmd := exec.Command("tail", tArgs...)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	return cmd.Run()
}

func launchdPlistPath() string {
	h, _ := os.UserHomeDir()
	return filepath.Join(h, "Library", "LaunchAgents", "com.veratheon.server.plist")
}

func systemdUnitPath() string {
	h, _ := os.UserHomeDir()
	return filepath.Join(h, ".config", "systemd", "user", "veratheon.service")
}
