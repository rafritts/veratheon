package main

import (
	"bufio"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/rafritts/veratheon/internal/app"
	"github.com/rafritts/veratheon/internal/mux/hostcfg"
	"github.com/rafritts/veratheon/internal/mux/peers"
)

func cmdUninstall(args []string) error {
	fs := flag.NewFlagSet("uninstall", flag.ContinueOnError)
	configDir := fs.String("config-dir", hostcfg.DefaultConfigDir(), "Config directory")
	yes := fs.Bool("yes", false, "Skip confirmation prompt")
	yesShort := fs.Bool("y", false, "Skip confirmation prompt")
	purge := fs.Bool("purge", false, "Also delete config directory (~/.veratheon)")
	keepBins := fs.Bool("keep-binaries", false, "Do not delete veratheon binaries")
	if err := fs.Parse(args); err != nil {
		return err
	}

	defaultDir := isDefaultConfigDir(*configDir)
	_, servePort := defaultPorts()
	fmt.Println("This will uninstall Veratheon from this machine:")
	fmt.Println("  - Stop the Veratheon server")
	if defaultDir {
		fmt.Println("  - Stop menu bar / tray app and remove launchd / systemd service units")
		fmt.Printf("  - Turn off Tailscale Serve on HTTPS port %d\n", servePort)
		fmt.Println("  - Remove Veratheon MCP entries from local coding agents")
	}
	fmt.Println("  - Unlink this machine from Veratheon Cloud (if linked)")
	if !*keepBins {
		fmt.Println("  - Delete veratheon and veratheon-tray binaries")
	}
	if *purge {
		fmt.Printf("  - Delete config directory %s\n", *configDir)
	} else {
		fmt.Printf("  - Keep config directory %s (pass --purge to remove it)\n", *configDir)
	}
	fmt.Println("  - Leave all tmux sessions untouched")
	fmt.Println()

	if !*yes && !*yesShort {
		fmt.Print("Continue? [y/N] ")
		line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
		ans := strings.ToLower(strings.TrimSpace(line))
		if ans != "y" && ans != "yes" {
			fmt.Println("Cancelled.")
			return nil
		}
	}

	// 1. Stop tray & remove tray autostart (default config dir only).
	if defaultDir {
		if bin := findTrayBinary(); bin != "" {
			_ = cmdTray([]string{"off"})
		}
		removeTrayAutostart()
	}

	// 2. Unlink from Veratheon Cloud if linked.
	if _, linked := app.LoadCloudConfig(*configDir); linked {
		if err := cmdUnlink([]string{"--config-dir", *configDir}); err != nil {
			fmt.Printf("Note: unlink reported: %v\n", err)
		}
	}

	// 3. Remove MCP registrations from local coding agents (default config dir only).
	if defaultDir {
		_ = cmdMCP([]string{"remove"})
	}

	// 4. Stop server and remove service units.
	_ = cmdStop([]string{"--config-dir", *configDir})
	if defaultDir {
		removeServiceUnits()
		// 5. Turn off Tailscale Serve on Veratheon's HTTPS port only.
		if ts := peers.FindTailscale(); ts != "" {
			_ = runQuick(8*time.Second, ts, "serve", "--https="+strconv.Itoa(servePort), "off")
		}
	}

	// 6. Remove binaries.
	if defaultDir && !*keepBins {
		removeInstalledBinaries()
	}

	// 7. Optionally purge config directory.
	if *purge {
		if err := removeConfigDir(*configDir); err != nil {
			return fmt.Errorf("remove config dir %s: %w", *configDir, err)
		}
		fmt.Printf("Removed config directory %s.\n", *configDir)
	} else {
		fmt.Printf("Kept config directory %s (run `rm -rf %s` to delete it).\n", *configDir, *configDir)
	}

	fmt.Println("Veratheon uninstalled. Your tmux sessions were left untouched.")
	return nil
}

func removeServiceUnits() {
	if runtime.GOOS == "darwin" {
		plist := launchdPlistPath()
		if _, err := os.Stat(plist); err == nil {
			_ = runQuick(5*time.Second, "launchctl", "unload", "-w", plist)
			_ = os.Remove(plist)
			fmt.Printf("Removed %s\n", plist)
		}
		return
	}
	if runtime.GOOS == "linux" {
		unit := systemdUnitPath()
		if _, err := os.Stat(unit); err == nil {
			if systemdUserActive() {
				_ = runQuick(5*time.Second, "systemctl", "--user", "disable", "--now", "veratheon.service")
			}
			_ = os.Remove(unit)
			if systemdUserActive() {
				_ = runQuick(5*time.Second, "systemctl", "--user", "daemon-reload")
			}
			fmt.Printf("Removed %s\n", unit)
		}
	}
}

func removeTrayAutostart() {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return
	}
	if runtime.GOOS == "darwin" {
		plist := filepath.Join(home, "Library", "LaunchAgents", "com.veratheon.tray.plist")
		if _, err := os.Stat(plist); err == nil {
			_ = runQuick(5*time.Second, "launchctl", "bootout", fmt.Sprintf("gui/%d/com.veratheon.tray", os.Getuid()))
			_ = os.Remove(plist)
		}
		return
	}
	if runtime.GOOS == "linux" {
		base := os.Getenv("XDG_CONFIG_HOME")
		if base == "" || !filepath.IsAbs(base) {
			base = filepath.Join(home, ".config")
		}
		_ = os.Remove(filepath.Join(base, "autostart", "veratheon-tray.desktop"))
	}
}

func removeInstalledBinaries() {
	seen := map[string]bool{}
	dirs := []string{}
	if exe, err := os.Executable(); err == nil {
		if real, err := filepath.EvalSymlinks(exe); err == nil {
			exe = real
		}
		dirs = append(dirs, filepath.Dir(exe))
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		dirs = append(dirs, filepath.Join(home, ".local", "bin"))
	}
	for _, dir := range dirs {
		if dir == "" || seen[dir] {
			continue
		}
		seen[dir] = true
		for _, name := range []string{"veratheon-tray", "veratheon"} {
			p := filepath.Join(dir, name)
			st, err := os.Lstat(p)
			if err != nil || st.IsDir() {
				continue
			}
			if err := os.Remove(p); err == nil {
				fmt.Printf("Removed %s\n", p)
			} else {
				fmt.Printf("Could not remove %s: %v\n", p, err)
			}
		}
	}
}

func isDefaultConfigDir(dir string) bool {
	a, err1 := filepath.Abs(strings.TrimSpace(dir))
	b, err2 := filepath.Abs(hostcfg.DefaultConfigDir())
	if err1 != nil || err2 != nil {
		return filepath.Clean(dir) == filepath.Clean(hostcfg.DefaultConfigDir())
	}
	return filepath.Clean(a) == filepath.Clean(b)
}

func removeConfigDir(dir string) error {
	raw := strings.TrimSpace(dir)
	if raw == "" {
		return fmt.Errorf("refusing to delete empty path")
	}
	abs, err := filepath.Abs(raw)
	if err != nil {
		return fmt.Errorf("resolve path %q: %w", dir, err)
	}
	clean := filepath.Clean(abs)
	if clean == "" || clean == "/" || clean == "." {
		return fmt.Errorf("refusing to delete unsafe path %q", dir)
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		homeClean := filepath.Clean(home)
		sep := string(filepath.Separator)
		if clean == homeClean || strings.HasPrefix(homeClean+sep, clean+sep) {
			return fmt.Errorf("refusing to delete home or ancestor directory %q", dir)
		}
	}
	return os.RemoveAll(clean)
}
