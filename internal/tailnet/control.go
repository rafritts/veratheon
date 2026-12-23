package tailnet

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
	"sync"
	"syscall"
	"time"

	"tailscale.com/ipn"
	"tailscale.com/ipn/ipnstate"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

// statusSource is the minimal subset of *local.Client used by the tailnet node.
type statusSource interface {
	StatusWithoutPeers(ctx context.Context) (*ipnstate.Status, error)
	StartLoginInteractive(ctx context.Context) error
	GetPrefs(ctx context.Context) (*ipn.Prefs, error)
	Start(ctx context.Context, opts ipn.Options) error
}

// loginWithKey signs in with an auth key without persisting it.
func (c *control) loginWithKey(ctx context.Context, key string) error {
	prefs, err := c.src.GetPrefs(ctx)
	if err != nil {
		return err
	}
	prefs.WantRunning = true
	if err := c.src.Start(ctx, ipn.Options{AuthKey: key, UpdatePrefs: prefs}); err != nil {
		return obs.E(obs.BadRequest, "the library did not accept the sign-in", nil)
	}
	st, err := c.src.StatusWithoutPeers(ctx)
	if err != nil {
		return err
	}
	if !st.HaveNodeKey {
		return c.src.StartLoginInteractive(ctx)
	}
	return nil
}

type control struct {
	src       statusSource
	hostname  string
	logUpload bool
	serving   func() bool
	logf      func(string, ...any)
}

const (
	missingMagicDNS = "magicdns"
	missingHTTPS    = "https-certificates"
	missingApproval = "device-approval"
)

type statusReply struct {
	Interface    int         `json:"interface"`
	BackendState string      `json:"backendState"`
	SignedIn     bool        `json:"signedIn"`
	AuthURL      string      `json:"authURL,omitempty"`
	Missing      []string    `json:"missing"`
	Hostname     string      `json:"hostname"`
	DNSName      string      `json:"dnsName,omitempty"`
	Origin       string      `json:"origin,omitempty"`
	Addresses    []string    `json:"addresses"`
	KeyExpiry    *time.Time  `json:"keyExpiry"`
	Serving      bool        `json:"serving"`
	LogUpload    bool        `json:"logUpload"`
	Version      versionInfo `json:"version"`
}

type versionInfo struct {
	Tailscale string `json:"tailscale"`
	Go        string `json:"go"`
}

func libraryVersion() versionInfo {
	v := versionInfo{Tailscale: "unknown", Go: runtime.Version()}
	if bi, ok := debug.ReadBuildInfo(); ok {
		for _, d := range bi.Deps {
			if d.Path == "tailscale.com" {
				v.Tailscale = d.Version
			}
		}
	}
	return v
}

func trimDot(s string) string { return strings.TrimSuffix(s, ".") }

func (c *control) status(ctx context.Context) (*statusReply, error) {
	st, err := c.src.StatusWithoutPeers(ctx)
	if err != nil {
		return nil, err
	}
	r := &statusReply{
		Interface:    1,
		BackendState: st.BackendState,
		SignedIn:     st.BackendState == "Running",
		Missing:      []string{},
		Hostname:     c.hostname,
		Addresses:    []string{},
		Serving:      c.serving(),
		LogUpload:    c.logUpload,
		Version:      libraryVersion(),
	}
	if st.BackendState == "NeedsLogin" {
		r.AuthURL = st.AuthURL
	}
	if st.BackendState == "NeedsMachineAuth" {
		r.Missing = append(r.Missing, missingApproval)
	}
	if st.BackendState == "Running" {
		r.Missing = append(r.Missing, missingPrereqs(st)...)
	}
	if s := st.Self; s != nil {
		if dns := trimDot(s.DNSName); dns != "" {
			r.DNSName = dns
			r.Origin = "https://" + dns
		}
		for _, ip := range s.TailscaleIPs {
			r.Addresses = append(r.Addresses, ip.String())
		}
		if s.KeyExpiry != nil && !s.KeyExpiry.IsZero() {
			t := s.KeyExpiry.UTC()
			r.KeyExpiry = &t
		}
	}
	return r, nil
}

// missingPrereqs is what a running node still lacks before its HTTPS listener can open.
func missingPrereqs(st *ipnstate.Status) []string {
	var m []string
	if st.CurrentTailnet == nil || !st.CurrentTailnet.MagicDNSEnabled {
		m = append(m, missingMagicDNS)
	}
	if len(st.CertDomains) == 0 {
		m = append(m, missingHTTPS)
	}
	return m
}

// lockDir holds an exclusive lock on dir while the node runs so a second process
// cannot open the same state directory concurrently.
func lockDir(dir string) (unlock func(), err error) {
	f, err := os.OpenFile(filepath.Join(dir, "helper.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		return nil, fmt.Errorf("another process is using this tailnet state directory")
	}
	var once sync.Once
	return func() { once.Do(func() { f.Close() }) }, nil
}

// ownDir verifies dir is a real directory owned by the current account.
func ownDir(dir string) error {
	fi, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if !fi.IsDir() {
		return fmt.Errorf("%s is not a directory", filepath.Base(dir))
	}
	if uid, ok := ownerOf(fi); ok && uid != os.Getuid() {
		return fmt.Errorf("the directory %s belongs to another account", filepath.Base(dir))
	}
	return nil
}

// checkPrivateDir verifies dir is owned by this account with mode 0700.
func checkPrivateDir(dir string) error {
	if err := ownDir(dir); err != nil {
		return err
	}
	fi, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if fi.Mode().Perm()&0o077 != 0 {
		return fmt.Errorf("the directory %s is open to other accounts (mode %o); it must be 0700", filepath.Base(dir), fi.Mode().Perm())
	}
	return nil
}
