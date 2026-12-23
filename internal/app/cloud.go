package app

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"runtime"
	"strings"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/mux/hostcfg"
)

// DefaultCloudURL is the hosted Veratheon control-plane URL.
const DefaultCloudURL = "https://veratheon.com"

// CloudConfig is persisted at <configDir>/cloud.json when the owner opts in via `veratheon login`.
type CloudConfig struct {
	URL    string `json:"url"`
	Token  string `json:"token"`
	Email  string `json:"email,omitempty"`
	HostID string `json:"hostId,omitempty"`
}

// LoadCloudConfig reads <configDir>/cloud.json if present.
func LoadCloudConfig(configDir string) (CloudConfig, bool) {
	var cfg CloudConfig
	if err := hostcfg.ReadJSON(configDir, "cloud.json", &cfg); err != nil {
		return CloudConfig{}, false
	}
	cfg.Token = strings.TrimSpace(cfg.Token)
	cfg.URL = strings.TrimRight(strings.TrimSpace(cfg.URL), "/")
	if cfg.URL == "" {
		cfg.URL = DefaultCloudURL
	}
	if cfg.Token == "" {
		return CloudConfig{}, false
	}
	return cfg, true
}

// startCloudHeartbeat periodically reports lightweight host metadata to the control plane
// ONLY when <configDir>/cloud.json exists. Terminal I/O and files are never sent.
func (s *Server) startCloudHeartbeat(ctx context.Context) {
	client := &http.Client{Timeout: 8 * time.Second}
	send := func() {
		cfg, ok := LoadCloudConfig(s.cfg.ConfigDir)
		if !ok {
			return
		}
		list, _ := s.sessions.List(ctx, false)
		waiting := 0
		for _, sess := range list.Sessions {
			if sess.Attention != nil {
				waiting++
			}
		}
		reach := s.reach.Get(false)
		payload := map[string]any{
			"name":        s.host.Name(),
			"color":       s.host.Color(),
			"origin":      reach.Address,
			"reach_state": reach.State,
			"build":       s.cfg.Build.ID,
			"os":          fmt.Sprintf("%s (%s)", runtime.GOOS, runtime.GOARCH),
			"port":        s.Port(),
			"sessions":    len(list.Sessions),
			"waiting":     waiting,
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
