package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"
)

func pidFile(dir string) string  { return filepath.Join(dir, "server.pid") }
func lockFile(dir string) string { return filepath.Join(dir, "server.lock") }
func logFile(dir string) string  { return filepath.Join(dir, "server.log") }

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

// isVeratheonPID verifies pid is alive and actually corresponds to a veratheon
// process so a recycled OS PID is never signaled by stop/update.
func isVeratheonPID(pid int) bool {
	if !pidAlive(pid) {
		return false
	}
	if runtime.GOOS == "linux" {
		if b, err := os.ReadFile(fmt.Sprintf("/proc/%d/cmdline", pid)); err == nil && len(b) > 0 {
			cmd := strings.ToLower(strings.ReplaceAll(string(b), "\x00", " "))
			return strings.Contains(cmd, "veratheon")
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "ps", "-p", strconv.Itoa(pid), "-o", "args=").Output()
	if err != nil {
		return false
	}
	return strings.Contains(strings.ToLower(string(out)), "veratheon")
}

// acquireServerLock holds a non-blocking exclusive flock on <configDir>/server.lock
// so two `veratheon serve` processes cannot share the same config directory.
func acquireServerLock(configDir string) (*os.File, error) {
	if err := os.MkdirAll(configDir, 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(lockFile(configDir), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("another Veratheon server is already using %s", configDir)
	}
	return f, nil
}
