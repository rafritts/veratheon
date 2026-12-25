package app

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"fmt"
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

// CloudConfig is persisted at <configDir>/cloud.json when the owner opts in via `veratheon login`.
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
	cfg.BrowserToken = GenerateBrowserToken()
	if err := hostcfg.WriteJSON(configDir, "cloud.json", cfg); err == nil {
		_ = os.Chmod(filepath.Join(configDir, "cloud.json"), 0o600)
	}
	return cfg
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
	want := peers.CanonicalOrigin(cfg.URL)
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

// startCloudHeartbeat periodically reports lightweight host metadata to the control plane
// ONLY when <configDir>/cloud.json exists. Terminal I/O and files are never sent.
func (s *Server) startCloudHeartbeat(ctx context.Context) {
	client := &http.Client{
		Timeout: 8 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	send := func() {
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
		resp, err := client.Do(req)
		if err != nil {
			return
		}
		_ = resp.Body.Close()
		if resp.StatusCode == http.StatusUnauthorized {
			s.logf("veratheon: cloud token rejected (run `veratheon login` to re-link)")
		}
	}

	select {
	case <-time.After(2 * time.Second):
		send()
	case <-ctx.Done():
		return
	}
	t := time.NewTicker(60 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-t.C:
			send()
		case <-ctx.Done():
			return
		}
	}
}
