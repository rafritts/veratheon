package tailnet

// The private socket: how the tyrant server (and later the `tyrant` command) asks the
// helper about the connection and tells it what to do. HTTP/1.1 with JSON bodies over a
// Unix socket that only the owner's account can open: the socket is 0600 inside a 0700
// directory owned by that account, and each connection's peer is checked to be the same
// account as the helper (defence in depth; the file modes already stop everyone else).
//
// Version 1 of the interface:
//
//	GET  /v1/status   the connection (see statusReply)
//	GET  /v1/devices  the tailnet's devices as this node sees them, in the shape of
//	                  `tailscale status --json` that peers.js reads (see devicesReply)
//	POST /v1/login    start an interactive sign-in; /v1/status then carries the link.
//	                  With a body {"authKey": "tskey-..."} it signs in with that key
//	                  instead. The key is held in memory for the sign-in only: it is not
//	                  written to the state directory, logged, or echoed back.
//	POST /v1/logout   sign this device out; its key stops working at once
//
// Anything else is 404, a wrong method 405. Nothing here is reachable from the tailnet.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/tailscale/peercred"
	"tailscale.com/ipn"
	"tailscale.com/ipn/ipnstate"
	"tailscale.com/tailcfg"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

// maxSocketPath is the longest socket path that works everywhere: sun_path holds 104
// bytes on macOS and 108 on Linux, including the terminating NUL.
const maxSocketPath = 103

// statusSource is what the socket needs from the node: *local.Client provides it.
type statusSource interface {
	StatusWithoutPeers(ctx context.Context) (*ipnstate.Status, error)
	Status(ctx context.Context) (*ipnstate.Status, error)
	StartLoginInteractive(ctx context.Context) error
	Logout(ctx context.Context) error
	GetPrefs(ctx context.Context) (*ipn.Prefs, error)
	Start(ctx context.Context, opts ipn.Options) error
}

// maxLoginBody bounds what POST /v1/login reads: an auth key is about 100 bytes.
const maxLoginBody = 4096

type loginRequest struct {
	AuthKey string `json:"authKey"`
}

// loginWithKey signs in with an auth key, as `tailscale up --auth-key` does: the backend
// is restarted with the key and its current settings, then asked to sign in if it has no
// node key yet. Errors never carry the key.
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
	// beforeLogin runs before an interactive sign-in starts (see pauseUploadsUntilSignedIn).
	beforeLogin func()
}

// Missing prerequisites, as /v1/status names them.
const (
	missingMagicDNS = "magicdns"
	missingHTTPS    = "https-certificates"
	missingApproval = "device-approval"
)

type statusReply struct {
	Interface int `json:"interface"`
	// The library's state: NoState, NeedsLogin, NeedsMachineAuth, Starting, Running, Stopped.
	BackendState string `json:"backendState"`
	SignedIn     bool   `json:"signedIn"`
	// The sign-in link, only while one is needed. Given out here and nowhere else.
	AuthURL string `json:"authURL,omitempty"`
	// What the tailnet lacks before tyrant can be served (magicdns, https-certificates,
	// device-approval), in the order they need fixing.
	Missing []string `json:"missing"`
	// The device name tyrant asked for, and the name and origin it was given.
	Hostname  string   `json:"hostname"`
	DNSName   string   `json:"dnsName,omitempty"`
	Origin    string   `json:"origin,omitempty"`
	Addresses []string `json:"addresses"`
	// When this device's key expires (RFC 3339), null when it does not.
	KeyExpiry *time.Time `json:"keyExpiry"`
	// The HTTPS listener on the tailnet is open.
	Serving   bool        `json:"serving"`
	LogUpload bool        `json:"logUpload"`
	Version   versionInfo `json:"version"`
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

// A device as peers.js's tailscaleOwned reads one from `tailscale status --json`: the same
// field names and meanings, and nothing more.
type deviceJSON struct {
	ID       tailcfg.StableNodeID `json:"ID"`
	HostName string               `json:"HostName"`
	DNSName  string               `json:"DNSName"`
	OS       string               `json:"OS"`
	UserID   tailcfg.UserID       `json:"UserID"`
	// The user who shared this device in, when it is not UserID: such a device is never
	// the owner's own, whatever UserID says.
	AltSharerUserID tailcfg.UserID `json:"AltSharerUserID,omitempty"`
	Tags            []string       `json:"Tags,omitempty"`
	ShareeNode      bool           `json:"ShareeNode,omitempty"`
	Online          bool           `json:"Online"`
}

type devicesReply struct {
	BackendState string                `json:"BackendState"`
	Self         *deviceJSON           `json:"Self"`
	Peer         map[string]deviceJSON `json:"Peer"`
}

func toDevice(p *ipnstate.PeerStatus) deviceJSON {
	d := deviceJSON{ID: p.ID, HostName: p.HostName, DNSName: p.DNSName, OS: p.OS, UserID: p.UserID, AltSharerUserID: p.AltSharerUserID, ShareeNode: p.ShareeNode, Online: p.Online}
	if p.Tags != nil && p.Tags.Len() > 0 {
		d.Tags = p.Tags.AsSlice()
	}
	return d
}

func (c *control) devices(ctx context.Context) (*devicesReply, error) {
	st, err := c.src.Status(ctx)
	if err != nil {
		return nil, err
	}
	r := &devicesReply{BackendState: st.BackendState, Peer: map[string]deviceJSON{}}
	if st.Self != nil {
		d := toDevice(st.Self)
		d.Online = st.BackendState == "Running"
		r.Self = &d
	}
	for _, p := range st.Peer {
		if p == nil {
			continue
		}
		r.Peer[string(p.ID)] = toDevice(p)
	}
	return r, nil
}

func (c *control) handler() http.Handler {
	mux := http.NewServeMux()
	reply := func(w http.ResponseWriter, v any, err error) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		if err != nil {
			c.logf("private socket: %v", err)
			w.WriteHeader(http.StatusServiceUnavailable)
			json.NewEncoder(w).Encode(map[string]string{"error": "The Tailscale library is not answering"})
			return
		}
		json.NewEncoder(w).Encode(v)
	}
	mux.HandleFunc("GET /v1/status", func(w http.ResponseWriter, r *http.Request) {
		v, err := c.status(r.Context())
		reply(w, v, err)
	})
	mux.HandleFunc("GET /v1/devices", func(w http.ResponseWriter, r *http.Request) {
		v, err := c.devices(r.Context())
		reply(w, v, err)
	})
	mux.HandleFunc("POST /v1/login", func(w http.ResponseWriter, r *http.Request) {
		var req loginRequest
		body, err := io.ReadAll(io.LimitReader(r.Body, maxLoginBody+1))
		if err == nil && len(body) > maxLoginBody {
			err = obs.E(obs.TooLarge, "too long", nil)
		}
		if err == nil && len(strings.TrimSpace(string(body))) > 0 {
			err = json.Unmarshal(body, &req)
		}
		if err != nil {
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			w.WriteHeader(http.StatusBadRequest)
			json.NewEncoder(w).Encode(map[string]string{"error": "The sign-in request could not be read"})
			return
		}
		if c.beforeLogin != nil {
			c.beforeLogin()
		}
		if key := strings.TrimSpace(req.AuthKey); key != "" {
			err = c.loginWithKey(r.Context(), key)
		} else {
			err = c.src.StartLoginInteractive(r.Context())
		}
		reply(w, map[string]bool{"ok": true}, err)
	})
	mux.HandleFunc("POST /v1/logout", func(w http.ResponseWriter, r *http.Request) {
		err := c.src.Logout(r.Context())
		if err == nil {
			c.logf("signed out")
		}
		reply(w, map[string]bool{"ok": true}, err)
	})
	return mux
}

// listenPrivate opens the socket at path. Its directory must already exist, belong to
// this account and allow nobody else in (0700); the helper never loosens or creates it,
// so a mistake by the caller fails loudly instead of opening a door. A stale socket from
// an earlier run is replaced; a socket something still answers on is left alone (another
// helper is running), and anything else at the path is an error. Closing the listener
// removes the socket only if the path still names this one.
func listenPrivate(path string) (net.Listener, error) {
	if !filepath.IsAbs(path) {
		return nil, fmt.Errorf("the socket path must be absolute")
	}
	if len(path) > maxSocketPath {
		return nil, fmt.Errorf("the socket path is %d bytes; at most %d work", len(path), maxSocketPath)
	}
	if err := checkPrivateDir(filepath.Dir(path)); err != nil {
		return nil, err
	}
	if fi, err := os.Lstat(path); err == nil {
		if fi.Mode()&os.ModeSocket == 0 {
			return nil, fmt.Errorf("something other than a socket is at the socket path")
		}
		if c, err := net.DialTimeout("unix", path, time.Second); err == nil {
			c.Close()
			return nil, fmt.Errorf("another helper is answering on the socket")
		}
		if err := os.Remove(path); err != nil {
			return nil, err
		}
	}
	ln, err := net.Listen("unix", path)
	if err != nil {
		return nil, err
	}
	ul := ln.(*net.UnixListener)
	ul.SetUnlinkOnClose(false)
	if err := os.Chmod(path, 0o600); err != nil {
		ln.Close()
		return nil, err
	}
	fi, err := os.Lstat(path)
	if err != nil {
		ln.Close()
		return nil, err
	}
	return &privateListener{sameUserListener: sameUserListener{Listener: ln, uid: strconv.Itoa(os.Getuid())}, path: path, fi: fi}, nil
}

type privateListener struct {
	sameUserListener
	path string
	fi   os.FileInfo
	once sync.Once
}

func (l *privateListener) Close() error {
	l.once.Do(func() {
		if cur, err := os.Lstat(l.path); err == nil && os.SameFile(cur, l.fi) {
			os.Remove(l.path)
		}
	})
	return l.sameUserListener.Close()
}

// lockDir holds an exclusive lock on dir for as long as the helper runs, so a second
// helper on the same state (and so the same device key) refuses to start.
func lockDir(dir string) (unlock func(), err error) {
	f, err := os.OpenFile(filepath.Join(dir, "helper.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		return nil, fmt.Errorf("another helper is using this state directory")
	}
	var once sync.Once
	return func() { once.Do(func() { f.Close() }) }, nil
}

// ownDir: a directory itself (not a link to one) owned by this account.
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

// checkPrivateDir: a directory owned by this account, with no access for group or others.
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

// sameUserListener drops connections from any other account.
type sameUserListener struct {
	net.Listener
	uid string
}

func (l *sameUserListener) Accept() (net.Conn, error) {
	for {
		c, err := l.Listener.Accept()
		if err != nil {
			return nil, err
		}
		creds, err := peercred.Get(c)
		if errors.Is(err, peercred.ErrNotImplemented) {
			return c, nil // the file modes still apply
		}
		if err == nil {
			if uid, ok := creds.UserID(); ok && uid == l.uid {
				return c, nil
			}
		}
		c.Close()
	}
}
