// Package app wires the Veratheon terminal multiplexer, Tailscale reachability,
// and multiplexer MCP endpoint into one HTTP/WS server.
package app

import (
	"context"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"github.com/rafritts/veratheon/internal/mux/agenthub"
	"github.com/rafritts/veratheon/internal/mux/attention"
	"github.com/rafritts/veratheon/internal/mux/control"
	"github.com/rafritts/veratheon/internal/mux/files"
	"github.com/rafritts/veratheon/internal/mux/hostcfg"
	"github.com/rafritts/veratheon/internal/mux/peers"
	"github.com/rafritts/veratheon/internal/mux/push"
	"github.com/rafritts/veratheon/internal/mux/sessions"
	"github.com/rafritts/veratheon/internal/mux/tmux"
	"github.com/rafritts/veratheon/web"
)

// BuildInfo describes the running binary build.
type BuildInfo struct {
	ID          string `json:"id"`
	Version     string `json:"version,omitempty"`
	Git         string `json:"git"`
	BuiltAt     string `json:"builtAt"`
	CommittedAt int64  `json:"committedAt"`
}

// Config configures a Veratheon Server instance.
type Config struct {
	ConfigDir          string
	Port               int
	ServePort          int
	PeerPort           int
	TmuxBin            string
	TmuxSocket         string
	Tag                string
	ExtraHosts         []string
	FixedPeers         []string
	HasFixed           bool
	SelfOrigin         string
	PushAllowHTTP      bool
	PushContact        string
	Build              BuildInfo
	SkipTailscaleCheck bool
	Logf               func(string, ...any)
}

// Server is the Veratheon HTTP, WebSocket, and multiplexer MCP server.
type Server struct {
	cfg       Config
	startedAt int64
	home      string
	logf      func(string, ...any)
	logRing   *LogRing

	tmux      *tmux.Client
	host      *hostcfg.Host
	devSet    *hostcfg.DeviceSettings
	icons     *hostcfg.Icons
	sizes     *control.SizeCoordinator
	hub       *agenthub.Hub
	attention *attention.Tracker
	sessions  *sessions.Store
	files     *files.Service
	images    *files.Images
	push      *push.Sender
	hostNames *peers.HostNames
	peers     *peers.Manager
	reach     *peers.ReachTracker
	presence  *Presence

	publicFS fs.FS
	iconsFS  fs.FS
	vendorFS fs.FS

	mu          sync.Mutex
	boundPort   int
	httpSrv     *http.Server
	reqCancel   context.CancelFunc
	onListening func(int)
	mcpHandler  http.Handler
	tsBin       string

	wsMu      sync.Mutex
	wsPending int
	wsClients map[*wsClient]struct{}
	wsTickets *wsTicketStore
	relays    *peers.RelayTracker
	viewMeta  map[*wsClient]RequestMeta
	ctrlPIDs  map[int]bool
	pushedSeq map[string]int
	pushMu    sync.Mutex
	pushQ     pushCoalescer

	tsMu         sync.Mutex
	tsIndex      map[string]tailnetNodeMeta
	tsMachine    map[string]any
	tsKnown      bool
	tsTagged     bool
	tsOwnerLogin string
	tsOwnedIPs   map[string]bool

	ownFontMu    sync.Mutex
	ownFontsAt   time.Time
	ownFontFiles map[string]string

	cloudMu         sync.Mutex
	cloudAt         time.Time
	cloudCfg        CloudConfig
	cloudLinked     bool
	cloudSyncCh     chan struct{}
	cloudSyncDigest string
	cloudSyncOrigin string
	cloudRejectedTk string
	cloudLinkMu     sync.Mutex
	upd             updateState
	cloudLinkClosed bool
	cloudLinkCancel context.CancelFunc
}

// New constructs a Server with all subsystems initialized and wired.
func New(cfg Config) (*Server, error) {
	if cfg.ConfigDir == "" {
		cfg.ConfigDir = hostcfg.DefaultConfigDir()
	}
	if err := os.MkdirAll(cfg.ConfigDir, 0o700); err != nil {
		return nil, err
	}
	if cfg.PeerPort <= 0 {
		cfg.PeerPort = 8372
	}
	if cfg.Tag == "" {
		cfg.Tag = os.Getenv("VERATHEON_TAG")
		if cfg.Tag == "" {
			cfg.Tag = "main"
		}
	}
	if !sessions.TagRe.MatchString(cfg.Tag) {
		return nil, fmt.Errorf("invalid tag %q", cfg.Tag)
	}
	if cfg.Build.ID == "" {
		cfg.Build.ID = "dev"
	}
	home, _ := os.UserHomeDir()
	ring := NewLogRing(200)
	baseLog := cfg.Logf
	if baseLog == nil {
		baseLog = func(string, ...any) {}
	}
	logf := func(format string, args ...any) {
		line := fmt.Sprintf(format, args...)
		ring.Add(line)
		baseLog("%s", line)
	}

	tm, err := tmux.New(cfg.TmuxBin, cfg.TmuxSocket)
	if err != nil {
		return nil, err
	}
	publicFS, err := fs.Sub(web.Assets, "assets/public")
	if err != nil {
		return nil, err
	}
	iconsFS, err := fs.Sub(web.Assets, "assets/icons")
	if err != nil {
		return nil, err
	}
	vendorFS, err := fs.Sub(web.Assets, "assets/vendor")
	if err != nil {
		return nil, err
	}
	icons, err := hostcfg.LoadIcons(iconsFS, ".")
	if err != nil {
		return nil, err
	}
	h := hostcfg.LoadHost(cfg.ConfigDir)
	ds := hostcfg.LoadDeviceSettings(cfg.ConfigDir)
	hub := agenthub.New(cfg.ConfigDir)
	sizes := control.NewSizeCoordinator(tm)
	ps, err := push.NewSender(push.Config{
		ConfigDir: cfg.ConfigDir,
		AllowHTTP: cfg.PushAllowHTTP,
		Contact:   cfg.PushContact,
		Logf:      logf,
	})
	if err != nil {
		return nil, err
	}

	s := &Server{
		cfg:          cfg,
		startedAt:    time.Now().UnixMilli(),
		home:         home,
		logf:         logf,
		logRing:      ring,
		tmux:         tm,
		host:         h,
		devSet:       ds,
		icons:        icons,
		sizes:        sizes,
		hub:          hub,
		files:        files.New(home, tm),
		images:       files.NewImages(filepath.Join(cfg.ConfigDir, "images")),
		push:         ps,
		presence:     NewPresence(),
		publicFS:     publicFS,
		iconsFS:      iconsFS,
		vendorFS:     vendorFS,
		boundPort:    cfg.Port,
		wsClients:    map[*wsClient]struct{}{},
		wsTickets:    newWSTicketStore(),
		relays:       peers.NewRelayTracker(),
		viewMeta:     map[*wsClient]RequestMeta{},
		ctrlPIDs:     map[int]bool{},
		pushedSeq:    map[string]int{},
		tsIndex:      map[string]tailnetNodeMeta{},
		ownFontFiles: map[string]string{},
		cloudSyncCh:  make(chan struct{}, 1),
		upd:          updateState{restartCh: make(chan RestartRequestedError, 1)},
	}

	var storeRef atomic.Pointer[sessions.Store]
	s.attention = attention.New(tm, func(ctx context.Context) ([]string, error) {
		st := storeRef.Load()
		if st == nil {
			return nil, nil
		}
		return st.OwnedIDs(ctx)
	})
	st := sessions.NewStore(sessions.Config{
		Tmux:       tm,
		Tag:        cfg.Tag,
		Home:       home,
		MarkScales: icons.MarkScales,
		Attention:  s.attention,
		Hub:        hub,
	})
	storeRef.Store(st)
	s.sessions = st

	tsBin, askMach := peers.MachineTailscaleBin()
	if cfg.HasFixed {
		askMach = false
	}
	s.tsBin = tsBin
	askTS := func() *peers.TailscaleStatusData {
		if !askMach || tsBin == "" {
			return nil
		}
		st := peers.TailscaleStatus(tsBin, 5*time.Second)
		s.observeTailscale(st)
		return st
	}
	s.hostNames = peers.NewHostNames(peers.HostNamesConfig{
		Extra:  cfg.ExtraHosts,
		Status: askTS,
	})
	s.peers = peers.NewManager(peers.ManagerConfig{
		ConfigDir: cfg.ConfigDir,
		HostID:    h.ID(),
		Port:      cfg.PeerPort,
		Fixed:     cfg.FixedPeers,
		HasFixed:  cfg.HasFixed,
		Status: func() *peers.TailscaleStatusData {
			st := askTS()
			s.hostNames.Observe(st)
			return st
		},
	})
	s.reach = peers.NewReachTracker(peers.ReachTrackerConfig{
		Port: s.Port,
		AskStatus: func() *peers.TailscaleStatusData {
			st := askTS()
			s.hostNames.Observe(st)
			return st
		},
		TSBin:   tsBin,
		AskMach: askMach,
	})

	s.attention.SetIgnorePIDs(s.ControlPIDs)
	s.attention.OnChange(func() {
		s.sessions.InvalidateCache()
		s.broadcastAttention()
		s.scheduleAnnounceAttention()
	})
	return s, nil
}

// SetMCPHandler mounts the unified Streamable HTTP MCP handler at /mcp.
func (s *Server) SetMCPHandler(h http.Handler) {
	s.mu.Lock()
	s.mcpHandler = h
	s.mu.Unlock()
}

// SetOnListening registers a callback invoked with the bound port right before Serve starts.
func (s *Server) SetOnListening(fn func(int)) {
	s.mu.Lock()
	s.onListening = fn
	s.mu.Unlock()
}

// Port returns the currently bound loopback TCP port.
func (s *Server) Port() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.boundPort > 0 {
		return s.boundPort
	}
	return s.cfg.Port
}

// Accessors for the unified MCP layer and CLI.
func (s *Server) Hub() *agenthub.Hub            { return s.hub }
func (s *Server) Sessions() *sessions.Store     { return s.sessions }
func (s *Server) Attention() *attention.Tracker { return s.attention }
func (s *Server) Files() *files.Service         { return s.files }
func (s *Server) Host() *hostcfg.Host           { return s.host }
func (s *Server) Peers() *peers.Manager         { return s.peers }
func (s *Server) Reach() *peers.ReachTracker    { return s.reach }
func (s *Server) Tmux() *tmux.Client            { return s.tmux }
func (s *Server) ConfigDir() string             { return s.cfg.ConfigDir }
func (s *Server) HomeDir() string               { return s.home }
func (s *Server) BuildInfo() BuildInfo          { return s.cfg.Build }

// ControlPIDs returns the union of active browser control-client and attention PIDs.
func (s *Server) ControlPIDs() map[int]bool {
	out := s.attention.PIDs()
	s.wsMu.Lock()
	for pid := range s.ctrlPIDs {
		out[pid] = true
	}
	s.wsMu.Unlock()
	return out
}

// RefreshLists invalidates session cache and notifies all open browser sockets.
func (s *Server) RefreshLists() {
	s.sessions.InvalidateCache()
	s.broadcastAttention()
}

// ListenAndServe binds 127.0.0.1:Port, verifies and configures Tailscale Serve,
// starts background services, and serves until ctx is cancelled.
func (s *Server) ListenAndServe(ctx context.Context) error {
	servePort := s.cfg.ServePort
	if servePort <= 0 {
		servePort = s.cfg.Port
	}
	var tsOrigin string
	var tsStatus *peers.TailscaleStatusData
	if !s.cfg.SkipTailscaleCheck && !s.cfg.HasFixed && s.cfg.Port > 0 {
		origin, st, tsErr := peers.EnsureTailscaleServeProxy(s.tsBin, servePort, s.cfg.Port, 15*time.Second)
		if tsErr != nil {
			return tsErr
		}
		tsOrigin = origin
		tsStatus = st
	}

	ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", s.cfg.Port))
	if err != nil {
		return err
	}
	port := ln.Addr().(*net.TCPAddr).Port
	if servePort <= 0 {
		servePort = port
	}

	if !s.cfg.SkipTailscaleCheck && !s.cfg.HasFixed && tsStatus == nil {
		origin, st, tsErr := peers.EnsureTailscaleServeProxy(s.tsBin, servePort, port, 15*time.Second)
		if tsErr != nil {
			_ = ln.Close()
			return tsErr
		}
		tsOrigin = origin
		tsStatus = st
	}
	if tsStatus != nil {
		s.observeTailscale(tsStatus)
		s.hostNames.Observe(tsStatus)
	}

	s.sessions.ReleaseStaleSizes(ctx)
	s.hostNames.Start()
	s.peers.Start()
	go s.images.Prune()

	reqCtx, reqCancel := context.WithCancel(ctx)
	s.mu.Lock()
	s.boundPort = port
	s.reqCancel = reqCancel
	s.httpSrv = &http.Server{
		Handler:           s,
		BaseContext:       func(net.Listener) context.Context { return reqCtx },
		ReadHeaderTimeout: 15 * time.Second,
		IdleTimeout:       2 * time.Minute,
	}
	srv := s.httpSrv
	onListening := s.onListening
	s.mu.Unlock()

	if onListening != nil {
		onListening(port)
	}

	if s.tmux.Version != [2]int{} && !s.tmux.VersionAtLeast(3, 4) {
		s.logf("warning: tmux %s detected; Veratheon requires tmux 3.4+", s.tmux.VersionText)
	}
	if tsOrigin != "" {
		s.logf("veratheon listening on http://127.0.0.1:%d (tailscale: %s, tmux: %s)", port, tsOrigin, s.tmux.Bin)
	} else {
		s.logf("veratheon listening on http://127.0.0.1:%d (tmux: %s)", port, s.tmux.Bin)
	}
	go s.startCloudSync(ctx)

	errCh := make(chan error, 1)
	go func() { errCh <- srv.Serve(ln) }()
	select {
	case <-ctx.Done():
		s.Close()
		return nil
	case req := <-s.upd.restartCh:
		s.Close()
		return &req
	case err := <-errCh:
		if err == http.ErrServerClosed {
			return nil
		}
		s.Close()
		return err
	}
}

// Close cleanly shuts down all subsystems and releases pinned tmux window sizes.
func (s *Server) Close() {
	s.cancelCloudLink()
	s.attention.Stop()
	s.hostNames.Stop()
	s.peers.Stop()

	s.mu.Lock()
	srv := s.httpSrv
	reqCancel := s.reqCancel
	s.reqCancel = nil
	s.mu.Unlock()

	if reqCancel != nil {
		reqCancel()
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	s.closeAllWS()
	if s.relays != nil {
		s.relays.Close()
	}
	if srv != nil {
		_ = srv.Shutdown(ctx)
	}
	s.sizes.ReleaseAll(ctx)
}

func (s *Server) hostInfo() map[string]any {
	info := s.host.Info(s.cfg.Build.ID, s.cfg.Build.CommittedAt)
	_, linked := s.currentCloudConfig()
	info["cloudLinked"] = linked
	return info
}

func (s *Server) selfOrigin() string {
	if n := peers.NormaliseOrigin(s.cfg.SelfOrigin, 0); n != "" {
		return n
	}
	if s.cfg.HasFixed {
		return fmt.Sprintf("http://127.0.0.1:%d", s.Port())
	}
	return s.peers.TailnetOrigin()
}
