package app

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"runtime"
	"time"
)

type cloudSyncPeerKey struct {
	HostID      string `json:"host_id"`
	Name        string `json:"name"`
	Color       string `json:"color,omitempty"`
	Origin      string `json:"origin"`
	Build       string `json:"build,omitempty"`
	CloudLinked *bool  `json:"cloud_linked,omitempty"`
}

func (s *Server) triggerCloudSync() {
	if s.cloudSyncCh == nil {
		return
	}
	select {
	case s.cloudSyncCh <- struct{}{}:
	default:
	}
}

// sendCloudSync syncs host metadata to Veratheon Cloud only when durable metadata
// has changed since the last successful sync (or when force is true).
// Returns (synced, shouldRetry).
func (s *Server) sendCloudSync(ctx context.Context, force bool) (bool, bool) {
	cfg, ok := LoadCloudConfig(s.cfg.ConfigDir)
	if !ok {
		s.cloudMu.Lock()
		s.cloudSyncDigest = ""
		s.cloudSyncOrigin = ""
		s.cloudRejectedTk = ""
		s.cloudMu.Unlock()
		return false, false
	}
	cfg = EnsureCloudBrowserToken(s.cfg.ConfigDir, cfg)
	s.invalidateCloudCache()

	s.cloudMu.Lock()
	lastDigest := s.cloudSyncDigest
	lastOrigin := s.cloudSyncOrigin
	rejectedTk := s.cloudRejectedTk
	s.cloudMu.Unlock()

	if !force && rejectedTk != "" && rejectedTk == cfg.Token {
		return false, false
	}

	reach := s.reach.Get(false)
	// Avoid wiping a valid Tailscale origin during a transient sleep/wake blip.
	if !force && reach.Address == "" && lastOrigin != "" {
		return false, false
	}

	cloudPeers := s.peers.CloudPeers()
	stablePeers := make([]cloudSyncPeerKey, len(cloudPeers))
	for i, p := range cloudPeers {
		stablePeers[i] = cloudSyncPeerKey{
			HostID:      p.HostID,
			Name:        p.Name,
			Color:       p.Color,
			Origin:      p.Origin,
			Build:       p.Build,
			CloudLinked: p.CloudLinked,
		}
	}
	osStr := fmt.Sprintf("%s (%s)", runtime.GOOS, runtime.GOARCH)
	name, color, port := s.host.Name(), s.host.Color(), s.Port()
	fp, err := json.Marshal(struct {
		URL, Token, BrowserToken, Name, Color, Origin, ReachState, Build, OS string
		Port                                                                 int
		Peers                                                                []cloudSyncPeerKey
	}{cfg.URL, cfg.Token, cfg.BrowserToken, name, color, reach.Address, reach.State, s.cfg.Build.ID, osStr, port, stablePeers})
	if err != nil {
		return false, false
	}
	sum := sha256.Sum256(fp)
	digest := hex.EncodeToString(sum[:])
	if !force && digest == lastDigest {
		return false, false
	}

	list, _ := s.sessions.List(ctx, false)
	waiting := 0
	for _, sess := range list.Sessions {
		if sess.Attention != nil {
			waiting++
		}
	}
	payload := map[string]any{
		"name":          name,
		"color":         color,
		"origin":        reach.Address,
		"reach_state":   reach.State,
		"build":         s.cfg.Build.ID,
		"os":            osStr,
		"port":          port,
		"sessions":      len(list.Sessions),
		"waiting":       waiting,
		"browser_token": cfg.BrowserToken,
		"peers":         cloudPeers,
	}
	b, err := json.Marshal(payload)
	if err != nil {
		return false, false
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, cfg.URL+"/api/hosts/heartbeat", bytes.NewReader(b))
	if err != nil {
		return false, false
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
		return false, true
	}
	_ = resp.Body.Close()
	switch {
	case resp.StatusCode >= 200 && resp.StatusCode < 300:
		s.cloudMu.Lock()
		s.cloudSyncDigest = digest
		s.cloudRejectedTk = ""
		if reach.Address != "" {
			s.cloudSyncOrigin = reach.Address
		}
		s.cloudMu.Unlock()
		return true, false
	case resp.StatusCode == http.StatusUnauthorized:
		s.cloudMu.Lock()
		s.cloudRejectedTk = cfg.Token
		s.cloudMu.Unlock()
		s.logf("veratheon: cloud token rejected (run `veratheon link` to re-link)")
		return false, false
	case resp.StatusCode >= 500 || resp.StatusCode == http.StatusTooManyRequests:
		return false, true
	default:
		return false, false
	}
}

// startCloudSync reports lightweight host metadata to the control plane on startup
// and whenever durable metadata changes — never polling idle hosts. Terminal I/O and
// files are never sent, and nothing is contacted unless <configDir>/cloud.json exists.
func (s *Server) startCloudSync(ctx context.Context) {
	s.peers.WhenVouched(5 * time.Second)
	select {
	case <-time.After(1 * time.Second):
	case <-ctx.Done():
		return
	}

	const minBackoff = 15 * time.Second
	const maxBackoff = 15 * time.Minute
	backoff := minBackoff
	var retryTimer *time.Timer
	var retryCh <-chan time.Time
	stopRetry := func() {
		if retryTimer != nil {
			retryTimer.Stop()
			retryTimer = nil
			retryCh = nil
		}
	}
	defer stopRetry()

	attempt := func() {
		_, retry := s.sendCloudSync(ctx, false)
		if retry {
			stopRetry()
			retryTimer = time.NewTimer(backoff)
			retryCh = retryTimer.C
			backoff = min(backoff*2, maxBackoff)
		} else {
			stopRetry()
			backoff = minBackoff
		}
	}

	attempt()
	checkTicker := time.NewTicker(60 * time.Second)
	defer checkTicker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-s.cloudSyncCh:
			attempt()
		case <-retryCh:
			attempt()
		case <-checkTicker.C:
			attempt()
		}
	}
}
