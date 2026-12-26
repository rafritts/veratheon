package main

import (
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

	var tsOrigin string
	if _, hasFixed := os.LookupEnv("VERATHEON_PEERS_FIXED"); !hasFixed {
		origin, _, err := peers.EnsureTailscaleServe(peers.FindTailscale(), *port, 15*time.Second)
		if err != nil {
			return err
		}
		tsOrigin = origin
	}

	// Prefer launchd/systemd only when using default configDir and default port (8372).
	defaultDir := hostcfg.DefaultConfigDir()
	if *configDir == defaultDir && *port == 8372 {
		if runtime.GOOS == "darwin" {
			plist := launchdPlistPath()
			if _, err := os.Stat(plist); err == nil {
				if err := exec.Command("launchctl", "load", "-w", plist).Run(); err != nil {
					return fmt.Errorf("launchctl load failed: %w", err)
				}
				if err := waitReady(*port, nil); err != nil {
					return err
				}
				fmt.Printf("Started Veratheon via launchd (%s)\n", tsOrigin)
				return nil
			}
		}
		if runtime.GOOS == "linux" && systemdUserActive() {
			unit := systemdUnitPath()
			if _, err := os.Stat(unit); err == nil {
				if err := exec.Command("systemctl", "--user", "start", "veratheon.service").Run(); err != nil {
					return fmt.Errorf("systemctl start failed: %w", err)
				}
				if err := waitReady(*port, nil); err != nil {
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
	if err := waitReady(*port, exited); err != nil {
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

func systemdUserActive() bool {
	if _, err := os.Stat("/run/systemd/system"); err != nil {
		return false
	}
	return exec.Command("systemctl", "--user", "show-environment").Run() == nil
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

func waitReady(port int, exited <-chan struct{}) error {
	url := fmt.Sprintf("http://127.0.0.1:%d/api/build", port)
	client := &http.Client{Timeout: 500 * time.Millisecond}
	for i := 0; i < 180; i++ {
		if exited != nil {
			select {
			case <-exited:
				return fmt.Errorf("server exited immediately (see veratheon logs)")
			default:
			}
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
	stoppedService := false
	if *configDir == hostcfg.DefaultConfigDir() {
		if runtime.GOOS == "darwin" {
			plist := launchdPlistPath()
			if _, err := os.Stat(plist); err == nil {
				if err := exec.Command("launchctl", "unload", plist).Run(); err == nil {
					stoppedService = true
				}
			}
		}
		if runtime.GOOS == "linux" {
			unit := systemdUnitPath()
			if _, err := os.Stat(unit); err == nil {
				if err := exec.Command("systemctl", "--user", "stop", "veratheon.service").Run(); err == nil {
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
				port = envInt("VERATHEON_PORT", 8372)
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
	port := fs.Int("port", envInt("VERATHEON_PORT", 8372), "Loopback port")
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
	port := envInt("VERATHEON_PORT", 8372)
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
