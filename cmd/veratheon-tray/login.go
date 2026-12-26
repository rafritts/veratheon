package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

const loginLabel = "com.veratheon.tray"

type LoginItem struct {
	Bin       string
	ConfigDir string
	Home      string
}

func xmlEscape(s string) string {
	r := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", "'", "&apos;")
	return r.Replace(s)
}

func (l LoginItem) customConfig() bool {
	return l.ConfigDir != "" && l.ConfigDir != filepath.Join(l.Home, ".veratheon")
}

func (l LoginItem) Plist() string {
	env := fmt.Sprintf("    <key>HOME</key>\n    <string>%s</string>\n", xmlEscape(l.Home))
	if l.customConfig() {
		env += fmt.Sprintf("    <key>VERATHEON_HOME</key>\n    <string>%s</string>\n", xmlEscape(l.ConfigDir))
	}
	return `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key>
  <string>` + loginLabel + `</string>
  <key>ProgramArguments</key>
  <array>
    <string>` + xmlEscape(l.Bin) + `</string>
  </array>
  <key>EnvironmentVariables</key>
  <dict>
` + env + `  </dict>
  <key>RunAtLoad</key>
  <true/>
  <key>KeepAlive</key>
  <dict>
    <key>SuccessfulExit</key>
    <false/>
  </dict>
  <key>LimitLoadToSessionType</key>
  <string>Aqua</string>
  <key>ProcessType</key>
  <string>Interactive</string>
</dict>
</plist>
`
}

func desktopQuote(s string) string {
	s = strings.NewReplacer("\r", "", "\n", "").Replace(s)
	if !strings.ContainsAny(s, " \t\"'\\><~|&;$*?#()`") {
		return strings.ReplaceAll(s, "%", "%%")
	}
	r := strings.NewReplacer(`\`, `\\\\`, `"`, `\\"`, "`", "\\\\`", `$`, `\\$`, "%", "%%")
	return `"` + r.Replace(s) + `"`
}

func (l LoginItem) Desktop() string {
	cmd := desktopQuote(l.Bin)
	if l.customConfig() {
		cmd = "env " + desktopQuote("VERATHEON_HOME="+l.ConfigDir) + " " + cmd
	}
	return `[Desktop Entry]
Type=Application
Name=Veratheon
Comment=Veratheon in the tray: its sessions and whether other devices can reach it
Exec=` + cmd + `
Terminal=false
NoDisplay=true
X-GNOME-Autostart-enabled=true
`
}

func (l LoginItem) Path(goos string) string {
	switch goos {
	case "darwin":
		return filepath.Join(l.Home, "Library", "LaunchAgents", loginLabel+".plist")
	case "linux", "freebsd", "openbsd", "netbsd":
		base := os.Getenv("XDG_CONFIG_HOME")
		if base == "" || !filepath.IsAbs(base) {
			base = filepath.Join(l.Home, ".config")
		}
		return filepath.Join(base, "autostart", "veratheon-tray.desktop")
	}
	return ""
}

func (l LoginItem) Text(goos string) string {
	if goos == "darwin" {
		return l.Plist()
	}
	return l.Desktop()
}

func loginSupported() bool {
	switch runtime.GOOS {
	case "darwin", "linux", "freebsd", "openbsd", "netbsd":
		return true
	}
	return false
}

func (l LoginItem) IsOn() bool {
	p := l.Path(runtime.GOOS)
	if p == "" {
		return false
	}
	_, err := os.Stat(p)
	return err == nil
}

func (l LoginItem) Write(startNow bool) error {
	p := l.Path(runtime.GOOS)
	if p == "" {
		return fmt.Errorf("no login item on %s", runtime.GOOS)
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, []byte(l.Text(runtime.GOOS)), 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp, p); err != nil {
		return err
	}
	if startNow && runtime.GOOS == "darwin" {
		domain := fmt.Sprintf("gui/%d", os.Getuid())
		_ = exec.Command("launchctl", "bootout", domain+"/"+loginLabel).Run()
		if out, err := exec.Command("launchctl", "bootstrap", domain, p).CombinedOutput(); err != nil {
			return fmt.Errorf("launchctl bootstrap: %s", strings.TrimSpace(string(out)))
		}
	}
	return nil
}

func (l LoginItem) Remove(stopNow bool) error {
	if stopNow && runtime.GOOS == "darwin" {
		_ = exec.Command("launchctl", "bootout", fmt.Sprintf("gui/%d/%s", os.Getuid(), loginLabel)).Run()
	}
	p := l.Path(runtime.GOOS)
	if p == "" {
		return nil
	}
	if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}
