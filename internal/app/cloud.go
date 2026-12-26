package app

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/rafritts/veratheon/internal/mux/hostcfg"
	"github.com/rafritts/veratheon/internal/mux/peers"
)

// DefaultCloudURL is the hosted Veratheon control-plane URL.
const DefaultCloudURL = "https://veratheon.com"

// CloudConfig is persisted at <configDir>/cloud.json when the owner opts in via `veratheon link`.
type CloudConfig struct {
	URL          string `json:"url"`
	Token        string `json:"token"`
	BrowserToken string `json:"browserToken,omitempty"`
	Email        string `json:"email,omitempty"`
	HostID       string `json:"hostId,omitempty"`
}

// GenerateBrowserToken creates a random per-host capability token used by the
// hosted web shell (https://veratheon.com/app/<slug>) to authenticate cross-origin
// requests directly to this host.
func GenerateBrowserToken() string {
	var b [32]byte
	_, _ = rand.Read(b[:])
	return "vth_brw_" + base64.RawURLEncoding.EncodeToString(b[:])
}

// LoadCloudConfig reads <configDir>/cloud.json if present.
func LoadCloudConfig(configDir string) (CloudConfig, bool) {
	var cfg CloudConfig
	if err := hostcfg.ReadJSON(configDir, "cloud.json", &cfg); err != nil {
		return CloudConfig{}, false
	}
	cfg.Token = strings.TrimSpace(cfg.Token)
	cfg.BrowserToken = strings.TrimSpace(cfg.BrowserToken)
	cfg.URL = strings.TrimRight(strings.TrimSpace(cfg.URL), "/")
	if cfg.URL == "" {
		cfg.URL = DefaultCloudURL
	}
	if cfg.Token == "" {
		return CloudConfig{}, false
	}
	return cfg, true
}

// EnsureCloudBrowserToken guarantees a linked CloudConfig carries a persisted BrowserToken.
func EnsureCloudBrowserToken(configDir string, cfg CloudConfig) CloudConfig {
	if cfg.BrowserToken != "" {
		return cfg
	}
	candidate := cfg
	candidate.BrowserToken = GenerateBrowserToken()
	if err := hostcfg.WriteJSON(configDir, "cloud.json", candidate); err != nil {
		return cfg
	}
	return candidate
}

func (s *Server) currentCloudConfig() (CloudConfig, bool) {
	s.cloudMu.Lock()
	if !s.cloudAt.IsZero() && time.Since(s.cloudAt) < 2*time.Second {
		cfg, ok := s.cloudCfg, s.cloudLinked
		s.cloudMu.Unlock()
		return cfg, ok
	}
	s.cloudMu.Unlock()

	cfg, ok := LoadCloudConfig(s.cfg.ConfigDir)
	s.cloudMu.Lock()
	s.cloudAt = time.Now()
	s.cloudCfg = cfg
	s.cloudLinked = ok
	s.cloudMu.Unlock()
	return cfg, ok
}

func (s *Server) invalidateCloudCache() {
	s.cloudMu.Lock()
	s.cloudAt = time.Time{}
	s.cloudMu.Unlock()
}

func (s *Server) isCloudOrigin(r *http.Request) bool {
	cfg, ok := s.currentCloudConfig()
	if !ok || cfg.BrowserToken == "" {
		return false
	}
	want := peers.NormaliseOrigin(cfg.URL, 0)
	got := peers.CanonicalOrigin(r.Header.Get("Origin"))
	return want != "" && got != "" && got == want
}

func (s *Server) hasCloudBrowserToken(r *http.Request) bool {
	cfg, ok := s.currentCloudConfig()
	if !ok || cfg.BrowserToken == "" {
		return false
	}
	tok := strings.TrimSpace(r.Header.Get("X-Veratheon-Token"))
	if tok == "" {
		if auth := r.Header.Get("Authorization"); len(auth) > 7 && strings.EqualFold(auth[:7], "bearer ") {
			tok = strings.TrimSpace(auth[7:])
		}
	}
	if tok == "" && isWSUpgrade(r) {
		tok = strings.TrimSpace(r.URL.Query().Get("token"))
	}
	if len(tok) != len(cfg.BrowserToken) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(tok), []byte(cfg.BrowserToken)) == 1
}

func isWSUpgrade(r *http.Request) bool {
	if r.URL.Path == "/ws" {
		return true
	}
	return peers.IsPeerRequest(r.URL.Path) && strings.EqualFold(r.Header.Get("Upgrade"), "websocket")
}

func (s *Server) isCloudPreflight(r *http.Request) bool {
	return r.Method == http.MethodOptions && s.isCloudOrigin(r)
}

func (s *Server) writeCloudPreflight(w http.ResponseWriter, r *http.Request) {
	writePreflight(w, r, "Content-Type, Authorization, X-Veratheon-Token")
}

func writePreflight(w http.ResponseWriter, r *http.Request, allowHeaders string) {
	h := w.Header()
	h.Set("Access-Control-Allow-Origin", r.Header.Get("Origin"))
	h.Set("Access-Control-Allow-Methods", "GET, HEAD, POST, PUT, DELETE")
	h.Set("Access-Control-Allow-Headers", allowHeaders)
	h.Set("Access-Control-Max-Age", "600")
	h.Set("Cache-Control", "no-store")
	if r.Header.Get("Access-Control-Request-Private-Network") == "true" {
		h.Set("Access-Control-Allow-Private-Network", "true")
	}
	w.WriteHeader(http.StatusNoContent)
}

func stripTokenQuery(raw string) string {
	u, err := url.ParseRequestURI(raw)
	if err != nil || u.RawQuery == "" {
		return raw
	}
	q := u.Query()
	if !q.Has("token") {
		return raw
	}
	q.Del("token")
	u.RawQuery = q.Encode()
	return u.RequestURI()
}

// CloudLinkStart describes an in-flight OAuth device-code link flow started on this host.
type CloudLinkStart struct {
	AlreadyLinked           bool   `json:"alreadyLinked,omitempty"`
	UserCode                string `json:"user_code,omitempty"`
	VerificationURI         string `json:"verification_uri,omitempty"`
	VerificationURIComplete string `json:"verification_uri_complete,omitempty"`
	ExpiresIn               int    `json:"expires_in,omitempty"`
}

func cloudBaseURL() string {
	if v := strings.TrimRight(strings.TrimSpace(os.Getenv("VERATHEON_CLOUD_URL")), "/"); v != "" {
		return v
	}
	return DefaultCloudURL
}

func (s *Server) cancelCloudLink() {
	s.cloudLinkMu.Lock()
	s.cloudLinkClosed = true
	cancel := s.cloudLinkCancel
	s.cloudLinkCancel = nil
	s.cloudLinkMu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// startCloudLink starts a device-code link flow against the configured Veratheon Cloud
// and polls in the background until approved so remote UI clicks can link a Tailscale peer
// without SSHing into it. Nothing is persisted until the owner approves the code on veratheon.com.
func (s *Server) startCloudLink(reqCtx context.Context, relink bool) (CloudLinkStart, error) {
	if !relink {
		if _, ok := LoadCloudConfig(s.cfg.ConfigDir); ok {
			s.invalidateCloudCache()
			return CloudLinkStart{AlreadyLinked: true}, nil
		}
	}
	base := cloudBaseURL()
	client := &http.Client{
		Timeout: 15 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	startPayload, _ := json.Marshal(map[string]any{
		"host_id":   s.host.ID(),
		"host_name": s.host.Name(),
		"os":        fmt.Sprintf("%s (%s)", runtime.GOOS, runtime.GOARCH),
	})
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, base+"/api/device/start", bytes.NewReader(startPayload))
	if err != nil {
		return CloudLinkStart{}, fmt.Errorf("contact %s: %w", base, err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return CloudLinkStart{}, fmt.Errorf("contact %s: %w", base, err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
	if resp.StatusCode != http.StatusOK {
		return CloudLinkStart{}, fmt.Errorf("cloud returned HTTP %d", resp.StatusCode)
	}
	var start struct {
		DeviceCode              string `json:"device_code"`
		UserCode                string `json:"user_code"`
		VerificationURI         string `json:"verification_uri"`
		VerificationURIComplete string `json:"verification_uri_complete"`
		Interval                int    `json:"interval"`
		ExpiresIn               int    `json:"expires_in"`
	}
	if err := json.Unmarshal(raw, &start); err != nil || start.DeviceCode == "" || start.UserCode == "" {
		return CloudLinkStart{}, fmt.Errorf("unexpected response from %s", base)
	}
	verifyComplete := start.VerificationURIComplete
	if !sameCloudOrigin(verifyComplete, base) {
		verifyComplete = base + "/link?code=" + url.QueryEscape(start.UserCode)
	}
	verifyURI := start.VerificationURI
	if !sameCloudOrigin(verifyURI, base) {
		verifyURI = base + "/link"
	}

	interval := time.Duration(start.Interval) * time.Second
	if interval < 2*time.Second {
		interval = 2 * time.Second
	}
	ttl := time.Duration(start.ExpiresIn) * time.Second
	if ttl <= 0 || ttl > 15*time.Minute {
		ttl = 10 * time.Minute
	}

	pollCtx, cancel := context.WithTimeout(context.Background(), ttl)
	s.cloudLinkMu.Lock()
	if s.cloudLinkClosed {
		s.cloudLinkMu.Unlock()
		cancel()
		return CloudLinkStart{}, fmt.Errorf("server is shutting down")
	}
	prev := s.cloudLinkCancel
	s.cloudLinkCancel = cancel
	s.cloudLinkMu.Unlock()
	if prev != nil {
		prev()
	}

	go s.pollCloudLink(pollCtx, cancel, base, start.DeviceCode, interval)

	return CloudLinkStart{
		UserCode:                start.UserCode,
		VerificationURI:         verifyURI,
		VerificationURIComplete: verifyComplete,
		ExpiresIn:               int(ttl / time.Second),
	}, nil
}

func sameCloudOrigin(raw, expectedBase string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" || u.User != nil {
		return false
	}
	bu, err := url.Parse(expectedBase)
	if err != nil || bu.Host == "" {
		return false
	}
	return strings.EqualFold(u.Scheme, bu.Scheme) && strings.EqualFold(u.Host, bu.Host)
}

func (s *Server) pollCloudLink(ctx context.Context, cancel context.CancelFunc, base, deviceCode string, interval time.Duration) {
	defer cancel()
	client := &http.Client{
		Timeout: 10 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	pollBody, _ := json.Marshal(map[string]string{"device_code": deviceCode})
	tk := time.NewTicker(interval)
	defer tk.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tk.C:
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/api/device/poll", bytes.NewReader(pollBody))
		if err != nil {
			return
		}
		req.Header.Set("Content-Type", "application/json")
		resp, err := client.Do(req)
		if err != nil {
			continue
		}
		pb, _ := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
		_ = resp.Body.Close()
		if resp.StatusCode >= 500 || resp.StatusCode == http.StatusTooManyRequests {
			continue
		}
		var poll struct {
			Status string `json:"status"`
			Token  string `json:"token"`
			Email  string `json:"email"`
		}
		if err := json.Unmarshal(pb, &poll); err != nil {
			continue
		}
		switch poll.Status {
		case "pending":
			continue
		case "approved":
			tok := strings.TrimSpace(poll.Token)
			if tok == "" {
				return
			}
			cfg := CloudConfig{
				URL:          base,
				Token:        tok,
				BrowserToken: GenerateBrowserToken(),
				Email:        poll.Email,
				HostID:       s.host.ID(),
			}
			if err := hostcfg.WriteJSON(s.cfg.ConfigDir, "cloud.json", cfg); err != nil {
				s.logf("veratheon: save cloud.json after link: %v", err)
				return
			}
			_ = os.Chmod(filepath.Join(s.cfg.ConfigDir, "cloud.json"), 0o600)
			s.invalidateCloudCache()
			s.sendCloudHeartbeat(ctx)
			s.logf("veratheon: linked host %q to %s", s.host.Name(), base)
			return
		default:
			return
		}
	}
}

func (s *Server) sendCloudHeartbeat(ctx context.Context) {
	cfg, ok := LoadCloudConfig(s.cfg.ConfigDir)
	if !ok {
		return
	}
	cfg = EnsureCloudBrowserToken(s.cfg.ConfigDir, cfg)
	s.invalidateCloudCache()
	list, _ := s.sessions.List(ctx, false)
	waiting := 0
	for _, sess := range list.Sessions {
		if sess.Attention != nil {
			waiting++
		}
	}
	reach := s.reach.Get(false)
	payload := map[string]any{
		"name":          s.host.Name(),
		"color":         s.host.Color(),
		"origin":        reach.Address,
		"reach_state":   reach.State,
		"build":         s.cfg.Build.ID,
		"os":            fmt.Sprintf("%s (%s)", runtime.GOOS, runtime.GOARCH),
		"port":          s.Port(),
		"sessions":      len(list.Sessions),
		"waiting":       waiting,
		"browser_token": cfg.BrowserToken,
		"peers":         s.peers.CloudPeers(),
	}
	b, err := json.Marshal(payload)
	if err != nil {
		return
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, cfg.URL+"/api/hosts/heartbeat", bytes.NewReader(b))
	if err != nil {
		return
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+cfg.Token)
	client := &http.Client{
		Timeout: 8 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	resp, err := client.Do(req)
	if err != nil {
		return
	}
	_ = resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized {
		s.logf("veratheon: cloud token rejected (run `veratheon link` to re-link)")
	}
}

// startCloudHeartbeat periodically reports lightweight host metadata to the control plane
// ONLY when <configDir>/cloud.json exists. Terminal I/O and files are never sent.
func (s *Server) startCloudHeartbeat(ctx context.Context) {
	s.peers.WhenVouched(5 * time.Second)
	select {
	case <-time.After(1 * time.Second):
		s.sendCloudHeartbeat(ctx)
	case <-ctx.Done():
		return
	}
	t := time.NewTicker(60 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-t.C:
			s.sendCloudHeartbeat(ctx)
		case <-ctx.Done():
			return
		}
	}
}
