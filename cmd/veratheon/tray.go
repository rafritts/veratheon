package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
)

func findTrayBinary() string {
	if exe, err := os.Executable(); err == nil {
		if real, err := filepath.EvalSymlinks(exe); err == nil {
			exe = real
		}
		cand := filepath.Join(filepath.Dir(exe), "veratheon-tray")
		if st, err := os.Stat(cand); err == nil && !st.IsDir() && st.Mode()&0o111 != 0 {
			return cand
		}
	}
	if home, err := os.UserHomeDir(); err == nil {
		cand := filepath.Join(home, ".local", "bin", "veratheon-tray")
		if st, err := os.Stat(cand); err == nil && !st.IsDir() && st.Mode()&0o111 != 0 {
			return cand
		}
	}
	if p, err := exec.LookPath("veratheon-tray"); err == nil {
		return p
	}
	return ""
}

func cmdTray(args []string) error {
	bin := findTrayBinary()
	if bin == "" {
		return fmt.Errorf("veratheon-tray binary not found (build with: make build-tray)")
	}
	if len(args) == 0 {
		cmd := exec.Command(bin)
		cmd.Stdin, cmd.Stdout, cmd.Stderr = nil, nil, nil
		cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
		if err := cmd.Start(); err != nil {
			return err
		}
		_ = cmd.Process.Release()
		fmt.Println("Started Veratheon menu bar item.")
		return nil
	}
	var pass []string
	switch args[0] {
	case "on":
		pass = []string{"login", "on", "--start"}
	case "off":
		pass = []string{"login", "off", "--stop"}
	case "status":
		pass = []string{"status"}
	default:
		pass = args
	}
	cmd := exec.Command(bin, pass...)
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	return cmd.Run()
}
