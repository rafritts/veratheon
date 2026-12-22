package tailnet

import (
	"context"
	"crypto/tls"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"sync"

	"tailscale.com/client/local"
	"tailscale.com/tsnet"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

// Config configures the in-process tsnet Tailscale node.
type Config struct {
	StateDir   string
	Hostname   string
	TargetPort int
	LogUpload  bool
	Verbose    bool
	ControlURL string
}

// Node is a live in-process tsnet node serving HTTPS to owner tailnet devices.
type Node struct {
	srv    *tsnet.Server
	lc     *local.Client
	ctl    *control
	front  *front
	unlock func()
	cancel context.CancelFunc
	once   sync.Once
}

// Start brings up an in-process tsnet node forwarding owner tailnet HTTPS
// traffic on :443 to 127.0.0.1:TargetPort.
func Start(ctx context.Context, cfg Config) (*Node, error) {
	if cfg.StateDir == "" || cfg.Hostname == "" || cfg.TargetPort <= 0 || cfg.TargetPort > 65535 {
		return nil, obs.E(obs.BadRequest, "tailnet: stateDir, hostname and targetPort are required", nil)
	}
	setLogUpload(cfg.LogUpload)
	logf := redactedLogf("tailnet: ")
	if err := os.MkdirAll(cfg.StateDir, 0o700); err != nil {
		return nil, err
	}
	if err := ownDir(cfg.StateDir); err != nil {
		return nil, err
	}
	_ = os.Chmod(cfg.StateDir, 0o700)
	if err := checkPrivateDir(cfg.StateDir); err != nil {
		return nil, err
	}
	unlock, err := lockDir(cfg.StateDir)
	if err != nil {
		return nil, err
	}
	srv := &tsnet.Server{
		Dir:        filepath.Clean(cfg.StateDir),
		Hostname:   cfg.Hostname,
		ControlURL: cfg.ControlURL,
		UserLogf:   redactedLogf("tailscale: "),
	}
	if cfg.Verbose {
		srv.Logf = redactedLogf("tailscale (verbose): ")
	}
	if err := srv.Start(); err != nil {
		unlock()
		return nil, err
	}
	lc, err := srv.LocalClient()
	if err != nil {
		_ = srv.Close()
		unlock()
		return nil, err
	}
	selfFn := func(ctx context.Context) (selfState, error) {
		st, err := lc.StatusWithoutPeers(ctx)
		if err != nil {
			return selfState{}, err
		}
		s := selfState{state: st.BackendState}
		if st.Self != nil {
			s.user = st.Self.UserID
			s.tagged = st.Self.Tags != nil && st.Self.Tags.Len() > 0
		}
		return s, nil
	}
	f := &front{
		status: lc,
		check:  &checker{who: lc, self: selfFn},
		listen: func() (net.Listener, error) { return srv.Listen("tcp", ":443") },
		wrap: func(l net.Listener) net.Listener {
			return tls.NewListener(l, &tls.Config{GetCertificate: lc.GetCertificate, MinVersion: tls.VersionTLS12})
		},
		watch: watchBus(lc),
		opts:  defaultFrontOptions(),
		logf:  logf,
	}
	f.logs = newLogLimiter(logf, f.opts.logEvery)
	f.next = newProxy(cfg.TargetPort, f.logs)
	c := &control{src: lc, hostname: cfg.Hostname, logUpload: cfg.LogUpload, serving: f.serving.Load, logf: logf}

	nctx, cancel := context.WithCancel(ctx)
	go f.run(nctx)
	return &Node{srv: srv, lc: lc, ctl: c, front: f, unlock: unlock, cancel: cancel}, nil
}

// StatusReply is the exported tailnet node status returned by Node.Status.
type StatusReply = statusReply

// DevicesReply is the exported tailnet device list returned by Node.Devices.
type DevicesReply = devicesReply

// Status returns the current tailnet node status (including auth URL when signing in).
func (n *Node) Status(ctx context.Context) (*StatusReply, error) {
	if n == nil || n.ctl == nil {
		return nil, obs.E(obs.Internal, "tailnet not running", nil)
	}
	return n.ctl.status(ctx)
}

// Devices returns the tailnet device list as this node sees it.
func (n *Node) Devices(ctx context.Context) (*DevicesReply, error) {
	if n == nil || n.ctl == nil {
		return nil, obs.E(obs.Internal, "tailnet not running", nil)
	}
	return n.ctl.devices(ctx)
}

// LoginWithKey signs in using a Tailscale auth key without persisting it.
func (n *Node) LoginWithKey(ctx context.Context, authKey string) error {
	if n == nil || n.ctl == nil {
		return obs.E(obs.Internal, "tailnet not running", nil)
	}
	return n.ctl.loginWithKey(ctx, authKey)
}

// StartLogin initiates interactive Tailscale sign-in and returns the auth URL.
func (n *Node) StartLogin(ctx context.Context) (string, error) {
	if n == nil || n.lc == nil {
		return "", obs.E(obs.Internal, "tailnet not running", nil)
	}
	if err := n.lc.StartLoginInteractive(ctx); err != nil {
		return "", err
	}
	st, err := n.lc.StatusWithoutPeers(ctx)
	if err != nil {
		return "", err
	}
	if st.AuthURL == "" {
		return "", fmt.Errorf("tailscale state is %s (no sign-in link)", st.BackendState)
	}
	return st.AuthURL, nil
}

// Logout signs this built-in Tailscale device out.
func (n *Node) Logout(ctx context.Context) error {
	if n == nil || n.lc == nil {
		return nil
	}
	return n.lc.Logout(ctx)
}

// Close shuts down the in-process tsnet server and releases the state lock.
func (n *Node) Close() {
	if n == nil {
		return
	}
	n.once.Do(func() {
		n.cancel()
		_ = n.srv.Close()
		if n.unlock != nil {
			n.unlock()
		}
	})
}
