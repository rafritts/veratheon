// Package peers manages peer host discovery, trust verification, Host-header
// allowlisting, HTTP/WebSocket peer relay, and reachability reporting.
package peers

import (
	"context"
	"encoding/json"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var (
	dnsRe    = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)+$`)
	schemeRe = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9+.-]*://`)
)

// TailscaleNode represents a peer or self node from `tailscale status --json`.
type TailscaleNode struct {
	ID              string   `json:"ID"`
	HostName        string   `json:"HostName"`
	DNSName         string   `json:"DNSName"`
	OS              string   `json:"OS"`
	UserID          int64    `json:"UserID"`
	AltSharerUserID int64    `json:"AltSharerUserID,omitempty"`
	Tags            []string `json:"Tags,omitempty"`
	ShareeNode      bool     `json:"ShareeNode,omitempty"`
	Online          bool     `json:"Online"`
	TailscaleIPs    []string `json:"TailscaleIPs,omitempty"`
}

// TailscaleUserProfile is the subset of a Tailscale user entry we inspect.
type TailscaleUserProfile struct {
	LoginName string `json:"LoginName"`
}

// TailscaleStatusData is the subset of `tailscale status --json` we inspect.
type TailscaleStatusData struct {
	BackendState string                          `json:"BackendState"`
	Self         *TailscaleNode                  `json:"Self"`
	Peer         map[string]TailscaleNode        `json:"Peer"`
	User         map[string]TailscaleUserProfile `json:"User"`
	CertDomains  []string                        `json:"CertDomains"`
}

// OwnedMachine is a tailnet device belonging to the same untagged user.
type OwnedMachine struct {
	DNS    string
	Online bool
}

// DNSName normalises a Tailscale DNS name (lowercase, no trailing dot), or "" if invalid.
func DNSName(v string) string {
	n := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(v), "."))
	if len(n) == 0 || len(n) > 253 || !dnsRe.MatchString(n) {
		return ""
	}
	return n
}

// HostOnly returns the lowercase host part of a Host header without port or trailing dot.
func HostOnly(header string) string {
	h := strings.ToLower(strings.TrimSpace(header))
	if h == "" {
		return ""
	}
	if strings.HasPrefix(h, "[") {
		i := strings.IndexByte(h, ']')
		if i < 0 {
			return ""
		}
		rest := h[i+1:]
		if rest != "" {
			if !strings.HasPrefix(rest, ":") || !validPortStr(rest[1:]) {
				return ""
			}
		}
		return h[:i+1]
	}
	if i := strings.IndexByte(h, ':'); i >= 0 {
		if !validPortStr(h[i+1:]) {
			return ""
		}
		h = h[:i]
	}
	return strings.TrimSuffix(h, ".")
}

func validPortStr(s string) bool {
	if len(s) == 0 || len(s) > 5 {
		return false
	}
	n := 0
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
		n = n*10 + int(s[i]-'0')
	}
	return n >= 1 && n <= 65535
}

// NormaliseOrigin canonicalises user-supplied peer input into scheme://host[:port].
func NormaliseOrigin(input string, defaultPort int) string {
	s := strings.TrimSpace(input)
	if s == "" {
		return ""
	}
	bare := !schemeRe.MatchString(s)
	if bare {
		s = "https://" + s
	}
	u, err := url.Parse(s)
	if err != nil {
		return ""
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "https" && scheme != "http" {
		return ""
	}
	if u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return ""
	}
	if u.Path != "" && u.Path != "/" {
		return ""
	}
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	if host == "" {
		return ""
	}
	if host != "localhost" && DNSName(host) == "" && net.ParseIP(host) == nil {
		return ""
	}
	port := u.Port()
	if bare && port == "" && defaultPort > 0 {
		port = strconv.Itoa(defaultPort)
	}
	if (scheme == "https" && port == "443") || (scheme == "http" && port == "80") {
		port = ""
	}
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	if port != "" {
		return scheme + "://" + host + ":" + port
	}
	return scheme + "://" + host
}

// CanonicalOrigin returns header only if it is already in canonical browser Origin form.
func CanonicalOrigin(header string) string {
	if header == "" || header == "null" {
		return ""
	}
	n := NormaliseOrigin(header, 0)
	if n != header {
		return ""
	}
	return header
}

// TailscaleOwned returns the owner's other machines from st, or nil when st is unusable.
func TailscaleOwned(st *TailscaleStatusData) []OwnedMachine {
	if st == nil {
		return nil
	}
	if st.BackendState != "" && st.BackendState != "Running" {
		return nil
	}
	if st.Self == nil || st.Self.UserID == 0 {
		return nil
	}
	if len(st.Self.Tags) > 0 {
		return []OwnedMachine{}
	}
	selfDNS := DNSName(st.Self.DNSName)
	seen := map[string]bool{}
	out := []OwnedMachine{}
	for _, p := range st.Peer {
		if p.UserID != st.Self.UserID || len(p.Tags) > 0 {
			continue
		}
		if p.AltSharerUserID != 0 || p.ShareeNode {
			continue
		}
		if st.Self.ID != "" && p.ID == st.Self.ID {
			continue
		}
		dns := DNSName(p.DNSName)
		if dns == "" || dns == selfDNS || seen[dns] {
			continue
		}
		seen[dns] = true
		out = append(out, OwnedMachine{DNS: dns, Online: p.Online})
	}
	return out
}

// TailscaleSelfOrigin returns this machine's own origin on the tailnet.
func TailscaleSelfOrigin(st *TailscaleStatusData, port int) string {
	if st == nil || st.Self == nil {
		return ""
	}
	dns := DNSName(st.Self.DNSName)
	if dns == "" {
		return ""
	}
	return NormaliseOrigin("https://"+dns+":"+strconv.Itoa(port), 0)
}

// TailscaleSelfNames returns this machine's own DNS name and matching CertDomains.
func TailscaleSelfNames(st *TailscaleStatusData) []string {
	if st == nil || st.Self == nil {
		return nil
	}
	own := DNSName(st.Self.DNSName)
	if own == "" {
		return nil
	}
	names := []string{own}
	dot := strings.IndexByte(own, '.')
	if dot < 0 {
		return names
	}
	suffix := own[dot:]
	seen := map[string]bool{own: true}
	for _, c := range st.CertDomains {
		n := DNSName(c)
		if n != "" && strings.HasSuffix(n, suffix) && !seen[n] {
			seen[n] = true
			names = append(names, n)
		}
	}
	return names
}

// IsWindowsTailscale reports whether bin points to Windows tailscale.exe (WSL interop).
func IsWindowsTailscale(bin string) bool {
	return strings.HasSuffix(strings.ToLower(strings.TrimSpace(bin)), ".exe")
}

// DefaultListenPort returns the local loopback port Veratheon should bind.
// On macOS and native Linux this matches externalPort (8372). On WSL2 using Windows
// tailscale.exe, Tailscale Serve binds externalPort on the Windows host, which collides
// with binding the same port inside WSL2 mirrored networking; binding externalPort+1
// locally while keeping --https=externalPort avoids the collision with zero config.
func DefaultListenPort(tsBin string, externalPort int) int {
	if externalPort <= 0 {
		return externalPort
	}
	if IsWindowsTailscale(tsBin) && externalPort < 65535 {
		return externalPort + 1
	}
	return externalPort
}

// FindTailscale locates the machine's tailscale binary (including Windows
// tailscale.exe via WSL interop when no Linux binary is present), or "" if absent.
func FindTailscale() string {
	if v := os.Getenv("VERATHEON_TAILSCALE_BIN"); v != "" {
		return v
	}
	return findTailscaleIn(
		os.Getenv("PATH"),
		[]string{"/usr/local/bin", "/opt/homebrew/bin", "/usr/bin", "/usr/sbin"},
		[]string{
			"/Applications/Tailscale.app/Contents/MacOS/Tailscale",
			"/mnt/c/Program Files/Tailscale/tailscale.exe",
			"/mnt/c/Program Files (x86)/Tailscale/tailscale.exe",
		},
	)
}

func findTailscaleIn(pathEnv string, extraDirs, extraBins []string) string {
	pathDirs := strings.Split(pathEnv, ":")
	candidates := make([]string, 0, len(pathDirs)*2+len(extraDirs)+len(extraBins))
	for _, d := range pathDirs {
		if d != "" {
			candidates = append(candidates, filepath.Join(d, "tailscale"))
		}
	}
	for _, d := range extraDirs {
		if d != "" {
			candidates = append(candidates, filepath.Join(d, "tailscale"))
		}
	}
	// Prefer native macOS/Linux binaries before Windows tailscale.exe via WSL interop.
	if len(extraBins) > 0 && !strings.HasSuffix(strings.ToLower(extraBins[0]), ".exe") {
		candidates = append(candidates, extraBins[0])
		extraBins = extraBins[1:]
	}
	for _, d := range pathDirs {
		if d != "" {
			candidates = append(candidates, filepath.Join(d, "tailscale.exe"))
		}
	}
	candidates = append(candidates, extraBins...)
	for _, p := range candidates {
		if fi, err := os.Stat(p); err == nil && !fi.IsDir() && fi.Mode()&0o111 != 0 {
			return p
		}
	}
	return ""
}

// TailscaleStatus runs `tailscale status --json` with timeout.
func TailscaleStatus(bin string, timeout time.Duration) *TailscaleStatusData {
	if bin == "" {
		return nil
	}
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, "status", "--json")
	cmd.WaitDelay = time.Second
	out, err := cmd.Output()
	if err != nil {
		return nil
	}
	var st TailscaleStatusData
	if json.Unmarshal(out, &st) != nil {
		return nil
	}
	return &st
}

// TailscaleRawJSON runs a read-only tailscale CLI command and decodes JSON into map[string]any.
func TailscaleRawJSON(bin string, args []string, timeout time.Duration) map[string]any {
	if bin == "" {
		return nil
	}
	if timeout <= 0 {
		timeout = 3 * time.Second
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.WaitDelay = time.Second
	out, err := cmd.Output()
	if err != nil {
		return nil
	}
	trimmed := strings.TrimSpace(string(out))
	if trimmed == "" {
		return map[string]any{}
	}
	var v map[string]any
	if json.Unmarshal([]byte(trimmed), &v) != nil {
		return nil
	}
	return v
}
