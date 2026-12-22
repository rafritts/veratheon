package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

const defaultPort = 8372

// configDir matches hostcfg.DefaultConfigDir: VERATHEON_HOME, then VERATHEON_CONFIG_DIR, else ~/.veratheon.
func configDir(getenv func(string) string, home string) string {
	if d := strings.TrimSpace(getenv("VERATHEON_HOME")); d != "" {
		return d
	}
	if d := strings.TrimSpace(getenv("VERATHEON_CONFIG_DIR")); d != "" {
		return d
	}
	return filepath.Join(home, ".veratheon")
}

func validPort(v string) int {
	v = strings.TrimSpace(v)
	if v == "" || len(v) > 5 {
		return 0
	}
	for _, c := range v {
		if c < '0' || c > '9' {
			return 0
		}
	}
	n, _ := strconv.Atoi(v)
	if n <= 0 || n >= 65536 {
		return 0
	}
	return n
}

// servicePort resolves Veratheon's loopback port:
// VERATHEON_PORT env, else port recorded in <cfg>/agent.json, else 8372.
func servicePort(getenv func(string) string, cfg string) int {
	if p := validPort(getenv("VERATHEON_PORT")); p != 0 {
		return p
	}
	if b, err := os.ReadFile(filepath.Join(cfg, "agent.json")); err == nil {
		var cred struct {
			Port int `json:"port"`
		}
		if json.Unmarshal(b, &cred) == nil && cred.Port > 0 && cred.Port < 65536 {
			return cred.Port
		}
	}
	return defaultPort
}

func executable(p string) bool {
	st, err := os.Stat(p)
	if err != nil || st.IsDir() {
		return false
	}
	return st.Mode()&0o111 != 0
}

// veratheonCommand locates the veratheon CLI binary without depending on a login shell PATH.
func veratheonCommand(getenv func(string) string, home, selfBin string) []string {
	if c := getenv("VERATHEON_TRAY_COMMAND"); c != "" {
		if executable(c) {
			return []string{c}
		}
		return nil
	}
	if selfBin != "" {
		if p := filepath.Join(filepath.Dir(selfBin), "veratheon"); executable(p) {
			return []string{p}
		}
	}
	if p := filepath.Join(home, ".local", "bin", "veratheon"); executable(p) {
		return []string{p}
	}
	if p, err := exec.LookPath("veratheon"); err == nil && executable(p) {
		return []string{p}
	}
	return nil
}

// commandEnv ensures a minimal PATH when launched from launchd/autostart.
func commandEnv(env []string) []string {
	out := make([]string, 0, len(env)+1)
	hasPath := false
	for _, e := range env {
		if strings.HasPrefix(e, "PATH=") {
			hasPath = true
			p := strings.TrimPrefix(e, "PATH=")
			for _, d := range []string{"/opt/homebrew/bin", "/usr/local/bin", "/usr/bin", "/bin", "/usr/sbin", "/sbin"} {
				if !strings.Contains(":"+p+":", ":"+d+":") {
					p += ":" + d
				}
			}
			e = "PATH=" + strings.TrimPrefix(p, ":")
		}
		out = append(out, e)
	}
	if !hasPath {
		out = append(out, "PATH=/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin:/usr/sbin:/sbin")
	}
	return out
}
